package server

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"

	"forgelink/internal/app"
	"forgelink/internal/assets"
	"forgelink/internal/config"
	"forgelink/internal/dashboard"
	"forgelink/internal/db"
	"forgelink/internal/events"
	"forgelink/internal/queue"
)

//go:embed static/*
var staticFS embed.FS

type Server struct {
	App       *app.App
	Config    *config.Config
	Store     *db.Store
	funcs     template.FuncMap
	limits    *rateLimiter
}

func New(a *app.App) (*Server, error) {
	funcs := template.FuncMap{
		"json": func(v any) string {
			raw, _ := json.MarshalIndent(v, "", "  ")
			return string(raw)
		},
		"raw": func(v []byte) string { return string(v) },
		"time": func(v any) string {
			switch t := v.(type) {
			case time.Time:
				return events.FormatTime(t)
			case *time.Time:
				if t == nil {
					return ""
				}
				return events.FormatTime(*t)
			default:
				return ""
			}
		},
		"replayable": func(state string) bool {
			return state == queue.DeliveryFailed || state == queue.DeliveryDeadLetter || state == queue.DeliverySucceeded
		},
	}
	return &Server{App: a, Config: a.Config, Store: a.Store, funcs: funcs, limits: newRateLimiter()}, nil
}

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(s.requestID)
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, app.NewError("method_not_allowed", "HTTP method is not allowed for this endpoint.", http.StatusMethodNotAllowed, nil))
	})
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, app.NewError("not_found", "Endpoint was not found.", http.StatusNotFound, nil))
	})
	r.Get("/healthz", s.healthz)
	r.Get("/readyz", s.readyz)
	r.Get("/metrics", s.prometheusMetrics)
	r.Handle("/static/*", http.FileServer(http.FS(staticFS)))
	r.Post("/hooks/forgejo/{repo_config_id}", s.handleWebhook)
	r.Route("/api/v1", func(r chi.Router) {
		r.Get("/metrics", s.jsonMetrics)
		r.Get("/openapi.yaml", s.openapi)
		r.Group(func(r chi.Router) {
			r.Use(s.auth)
			r.Get("/events", s.apiEvents)
			r.Get("/events/{event_id}", s.apiEvent)
			r.Get("/deliveries", s.apiDeliveries)
			r.Get("/deliveries/{delivery_id}", s.apiDelivery)
			r.Post("/deliveries/{delivery_id}/replay", s.apiReplay)
			r.Get("/audit", s.apiAudit)
			r.Get("/config/summary", s.apiConfigSummary)
		})
	})
	if s.Config.Server.DashboardEnabled {
		r.Group(func(r chi.Router) {
			r.Use(s.auth)
			r.Get("/", s.dashboardIndex)
			r.Get("/events", s.dashboardEvents)
			r.Get("/events/{event_id}", s.dashboardEvent)
			r.Get("/deliveries", s.dashboardDeliveries)
			r.Get("/deliveries/{delivery_id}", s.dashboardDelivery)
			r.Get("/config", s.dashboardConfig)
			r.Get("/health", s.dashboardHealth)
		})
	}
	return r
}

func (s *Server) Serve(ctx context.Context) error {
	httpServer := &http.Server{
		Addr:              s.Config.Server.Listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- httpServer.ListenAndServe()
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		return ctx.Err()
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func (s *Server) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := r.Header.Get("X-Request-ID")
		if !validRequestID(reqID) {
			reqID = events.NewID("req")
		}
		w.Header().Set("X-Request-ID", reqID)
		ctx := context.WithValue(r.Context(), requestIDKey{}, reqID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.Config.Server.DashboardAuth.Enabled {
			next.ServeHTTP(w, r)
			return
		}
		username, password, ok := r.BasicAuth()
		expectedUser := s.Config.Server.DashboardAuth.Username
		expectedPassword := os.Getenv(s.Config.Server.DashboardAuth.PasswordEnv)
		if expectedPassword == "" || !ok || subtle.ConstantTimeCompare([]byte(username), []byte(expectedUser)) != 1 || subtle.ConstantTimeCompare([]byte(password), []byte(expectedPassword)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="ForgeLink"`)
			writeError(w, r, app.NewError("unauthorized", "Dashboard/API credentials are required.", http.StatusUnauthorized, nil))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, app.NewError("method_not_allowed", "Webhook endpoint only accepts POST.", http.StatusMethodNotAllowed, nil))
		return
	}
	sourceIP := s.sourceIP(r)
	if !s.allowedSource(sourceIP) {
		writeError(w, r, app.NewError("unauthorized", "Webhook source IP is not allowed.", http.StatusUnauthorized, nil))
		return
	}
	rateLimitRPM := s.Config.Security.RateLimitRPMValue()
	if rateLimitRPM > 0 && !s.limits.allow(sourceIP, rateLimitRPM) {
		writeError(w, r, app.NewError("rate_limited", "Webhook rate limit exceeded for source IP.", http.StatusTooManyRequests, nil))
		return
	}
	ct := r.Header.Get("Content-Type")
	if ct == "" || !strings.HasPrefix(ct, "application/json") {
		writeError(w, r, app.NewError("invalid_request", "Webhook Content-Type must be application/json.", http.StatusBadRequest, nil))
		return
	}
	max := s.Config.Security.MaxBodyBytes
	if max <= 0 {
		max = 2 << 20
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, r, app.NewError("payload_too_large", "Webhook payload exceeds configured body size limit.", http.StatusRequestEntityTooLarge, nil))
			return
		}
		writeError(w, r, app.NewError("invalid_request", "Webhook payload could not be read.", http.StatusBadRequest, nil))
		return
	}
	result, err := s.App.ProcessPayload(r.Context(), chi.URLParam(r, "repo_config_id"), r.Header, body, sourceIP, requestID(r))
	if err != nil {
		writeError(w, r, err)
		return
	}
	status := http.StatusOK
	if result.Status == "accepted" {
		status = http.StatusAccepted
	}
	writeJSON(w, status, result)
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Ping(r.Context()); err != nil {
		writeError(w, r, app.NewError("service_unavailable", "SQLite is not ready.", http.StatusServiceUnavailable, nil))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) jsonMetrics(w http.ResponseWriter, r *http.Request) {
	m, err := s.App.Metrics(r.Context())
	if err != nil {
		writeError(w, r, app.NewError("service_unavailable", "Metrics unavailable.", http.StatusServiceUnavailable, nil))
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) prometheusMetrics(w http.ResponseWriter, r *http.Request) {
	text, err := s.App.PrometheusMetrics(r.Context())
	if err != nil {
		writeError(w, r, app.NewError("service_unavailable", "Metrics unavailable.", http.StatusServiceUnavailable, nil))
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = w.Write([]byte(text))
}

func (s *Server) openapi(w http.ResponseWriter, r *http.Request) {
	raw, err := assets.OpenAPIYAML()
	if err != nil {
		writeError(w, r, app.NewError("not_found", "api/openapi.yaml is not available.", http.StatusNotFound, nil))
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	_, _ = w.Write(raw)
}

func (s *Server) apiEvents(w http.ResponseWriter, r *http.Request) {
	page := parsePage(r)
	filter := db.EventFilter{
		RepoConfigID: r.URL.Query().Get("repo"),
		Status:       r.URL.Query().Get("status"),
		EventName:    r.URL.Query().Get("event"),
		Branch:       r.URL.Query().Get("branch"),
		Tag:          r.URL.Query().Get("tag"),
		Actor:        r.URL.Query().Get("actor"),
		From:         r.URL.Query().Get("from"),
		To:           r.URL.Query().Get("to"),
	}
	result, err := s.Store.ListEvents(r.Context(), filter, page)
	if err != nil {
		writeError(w, r, app.NewError("service_unavailable", "Could not list events.", http.StatusServiceUnavailable, nil))
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) apiEvent(w http.ResponseWriter, r *http.Request) {
	event, err := s.Store.GetEvent(r.Context(), chi.URLParam(r, "event_id"))
	if err != nil {
		writeError(w, r, app.NewError("not_found", "Event was not found.", http.StatusNotFound, nil))
		return
	}
	deliveries, _ := s.Store.ListDeliveries(r.Context(), db.DeliveryFilter{EventID: event.ID}, db.Pagination{Page: 1, Limit: 200})
	reports, _ := s.Store.ListStatusReportsByEvent(r.Context(), event.ID)
	linked := []*queue.Delivery{}
	for _, d := range deliveries.Items {
		full, _ := s.Store.GetDelivery(r.Context(), d.ID)
		if full != nil {
			linked = append(linked, full)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"event": event, "deliveries": linked, "status_reports": reports})
}

func (s *Server) apiDeliveries(w http.ResponseWriter, r *http.Request) {
	result, err := s.Store.ListDeliveries(r.Context(), db.DeliveryFilter{
		RepoConfigID:  r.URL.Query().Get("repo"),
		DestinationID: r.URL.Query().Get("destination"),
		Adapter:       r.URL.Query().Get("adapter"),
		State:         r.URL.Query().Get("state"),
		From:          r.URL.Query().Get("from"),
		To:            r.URL.Query().Get("to"),
	}, parsePage(r))
	if err != nil {
		writeError(w, r, app.NewError("service_unavailable", "Could not list deliveries.", http.StatusServiceUnavailable, nil))
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) apiDelivery(w http.ResponseWriter, r *http.Request) {
	delivery, err := s.Store.GetDelivery(r.Context(), chi.URLParam(r, "delivery_id"))
	if err != nil {
		writeError(w, r, app.NewError("not_found", "Delivery was not found.", http.StatusNotFound, nil))
		return
	}
	writeJSON(w, http.StatusOK, delivery)
}

func (s *Server) apiReplay(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if r.FormValue("confirm") != "true" {
		writeError(w, r, app.NewError("invalid_request", "Replay requires confirm=true.", http.StatusBadRequest, nil))
		return
	}
	actorID := "local"
	if user, _, ok := r.BasicAuth(); ok && user != "" {
		actorID = user
	}
	delivery, err := s.App.TriggerManualReplay(r.Context(), chi.URLParam(r, "delivery_id"), app.AuditActor{Type: "api", ID: actorID, Metadata: map[string]any{"source_ip": s.sourceIP(r), "request_id": requestID(r)}}, true)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, delivery)
}

func (s *Server) apiAudit(w http.ResponseWriter, r *http.Request) {
	items, err := s.Store.ListAudit(r.Context(), parsePage(r))
	if err != nil {
		writeError(w, r, app.NewError("service_unavailable", "Could not list audit log.", http.StatusServiceUnavailable, nil))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) apiConfigSummary(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, config.RedactedSummary(s.Config))
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, data map[string]any) {
	data["Version"] = Version
	data["Uptime"] = time.Since(s.App.Started).Round(time.Second).String()
	tmpl, err := template.New("dashboard").Funcs(s.funcs).ParseFS(dashboard.Templates, "templates/layout.html", "templates/"+name)
	if err != nil {
		writeError(w, r, app.NewError("internal_error", err.Error(), http.StatusInternalServerError, nil))
		return
	}
	if err := tmpl.ExecuteTemplate(w, name, data); err != nil {
		writeError(w, r, app.NewError("internal_error", err.Error(), http.StatusInternalServerError, nil))
	}
}

var Version = "dev"

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var appErr *app.Error
	if !errors.As(err, &appErr) {
		appErr = app.NewError("internal_error", "Unexpected internal error.", http.StatusInternalServerError, nil)
	}
	if appErr.Status == 0 {
		appErr.Status = http.StatusInternalServerError
	}
	body := map[string]any{"code": appErr.Code, "message": appErr.Message, "request_id": requestID(r)}
	if len(appErr.Details) > 0 {
		body["details"] = appErr.Details
	}
	writeJSON(w, appErr.Status, map[string]any{"error": body})
}

func requestID(r *http.Request) string {
	if v, ok := r.Context().Value(requestIDKey{}).(string); ok {
		return v
	}
	return ""
}

type requestIDKey struct{}

func validRequestID(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if r > unicode.MaxASCII || r < 0x21 || r == 0x7f {
			return false
		}
	}
	return true
}

func parsePage(r *http.Request) db.Pagination {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	return db.Pagination{Page: page, Limit: limit}
}

type rateLimiter struct {
	mu          sync.Mutex
	windows     map[string]rateWindow
	lastCleanup time.Time
}

type rateWindow struct {
	start time.Time
	count int
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{windows: map[string]rateWindow{}}
}

func (r *rateLimiter) allow(key string, rpm int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if r.lastCleanup.IsZero() || now.Sub(r.lastCleanup) >= time.Minute {
		for existingKey, window := range r.windows {
			if now.Sub(window.start) >= 2*time.Minute {
				delete(r.windows, existingKey)
			}
		}
		r.lastCleanup = now
	}
	w := r.windows[key]
	if w.start.IsZero() || now.Sub(w.start) >= time.Minute {
		w = rateWindow{start: now}
	}
	w.count++
	r.windows[key] = w
	return w.count <= rpm
}

func (s *Server) sourceIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer := net.ParseIP(host)
	if peer == nil || !ipAllowed(peer, s.Config.Server.TrustedProxyCIDRs) {
		return host
	}
	xff := r.Header.Get("X-Forwarded-For")
	if xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if ip := net.ParseIP(first); ip != nil {
			return first
		}
		s.auditInvalidForwardedHeader(r, "X-Forwarded-For")
	}
	if xr := r.Header.Get("X-Real-IP"); xr != "" {
		if ip := net.ParseIP(strings.TrimSpace(xr)); ip != nil {
			return ip.String()
		}
		s.auditInvalidForwardedHeader(r, "X-Real-IP")
	}
	return host
}

func (s *Server) auditInvalidForwardedHeader(r *http.Request, header string) {
	if s.Store == nil {
		return
	}
	_ = s.Store.AddAuditEntry(r.Context(), &db.AuditEntry{
		ID:        events.NewID("aud"),
		ActorType: "webhook",
		ActorID:   "unknown",
		Level:     "warn",
		Message:   "invalid_forwarded_ip_header",
		Metadata: map[string]any{
			"header":     header,
			"request_id": requestID(r),
			"remote_addr": r.RemoteAddr,
		},
		CreatedAt: time.Now().UTC(),
	})
}

func (s *Server) allowedSource(source string) bool {
	if len(s.Config.Security.AllowedSourceCIDRs) == 0 {
		return true
	}
	ip := net.ParseIP(source)
	return ip != nil && ipAllowed(ip, s.Config.Security.AllowedSourceCIDRs)
}

func ipAllowed(ip net.IP, ranges []string) bool {
	for _, raw := range ranges {
		if candidate := net.ParseIP(raw); candidate != nil && candidate.Equal(ip) {
			return true
		}
		if _, cidr, err := net.ParseCIDR(raw); err == nil && cidr.Contains(ip) {
			return true
		}
	}
	return false
}
