package server

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"forgelink/internal/app"
	"forgelink/internal/config"
	"forgelink/internal/db"
	"forgelink/internal/queue"
)

func (s *Server) dashboardIndex(w http.ResponseWriter, r *http.Request) {
	metrics, _ := s.App.Metrics(r.Context())
	base := strings.TrimRight(s.Config.Server.PublicBaseURL, "/")
	if base == "" {
		base = "http://" + r.Host
	}
	s.render(w, r, "index.html", map[string]any{
		"Metrics": metrics,
		"Repos":   s.Config.Repositories,
		"BaseURL": base,
	})
}

func (s *Server) dashboardEvents(w http.ResponseWriter, r *http.Request) {
	page, _ := s.Store.ListEvents(r.Context(), db.EventFilter{
		RepoConfigID: r.URL.Query().Get("repo"),
		Status:       r.URL.Query().Get("status"),
		EventName:    r.URL.Query().Get("event"),
		Branch:       r.URL.Query().Get("branch"),
		Tag:          r.URL.Query().Get("tag"),
		Actor:        r.URL.Query().Get("actor"),
		From:         r.URL.Query().Get("from"),
		To:           r.URL.Query().Get("to"),
	}, parsePage(r))
	s.render(w, r, "events.html", map[string]any{"Events": page.Items})
}

func (s *Server) dashboardEvent(w http.ResponseWriter, r *http.Request) {
	event, err := s.Store.GetEvent(r.Context(), chi.URLParam(r, "event_id"))
	if err != nil {
		writeError(w, r, app.NewError("not_found", "Event was not found.", http.StatusNotFound, nil))
		return
	}
	page, _ := s.Store.ListDeliveries(r.Context(), db.DeliveryFilter{EventID: event.ID}, db.Pagination{Page: 1, Limit: 200})
	deliveries := []*queue.Delivery{}
	autoRefresh := false
	for _, d := range page.Items {
		full, _ := s.Store.GetDelivery(r.Context(), d.ID)
		if full != nil {
			deliveries = append(deliveries, full)
			if full.State == queue.DeliveryPending || full.State == queue.DeliveryRunning {
				autoRefresh = true
			}
		}
	}
	reports, _ := s.Store.ListStatusReportsByEvent(r.Context(), event.ID)
	s.render(w, r, "event_detail.html", map[string]any{
		"Event":         event,
		"Deliveries":    deliveries,
		"StatusReports": reports,
		"AutoRefresh":   autoRefresh,
	})
}

func (s *Server) dashboardDeliveries(w http.ResponseWriter, r *http.Request) {
	page, _ := s.Store.ListDeliveries(r.Context(), db.DeliveryFilter{
		RepoConfigID:  r.URL.Query().Get("repo"),
		DestinationID: r.URL.Query().Get("destination"),
		Adapter:       r.URL.Query().Get("adapter"),
		State:         r.URL.Query().Get("state"),
		From:          r.URL.Query().Get("from"),
		To:            r.URL.Query().Get("to"),
	}, parsePage(r))
	s.render(w, r, "deliveries.html", map[string]any{"Deliveries": page.Items})
}

func (s *Server) dashboardDelivery(w http.ResponseWriter, r *http.Request) {
	delivery, err := s.Store.GetDelivery(r.Context(), chi.URLParam(r, "delivery_id"))
	if err != nil {
		writeError(w, r, app.NewError("not_found", "Delivery was not found.", http.StatusNotFound, nil))
		return
	}
	event, _ := s.Store.GetEvent(r.Context(), delivery.EventID)
	s.render(w, r, "delivery_detail.html", map[string]any{"Delivery": delivery, "Event": event})
}

func (s *Server) dashboardConfig(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "config.html", map[string]any{"Summary": config.RedactedSummary(s.Config)})
}

func (s *Server) dashboardHealth(w http.ResponseWriter, r *http.Request) {
	sqlite := "ok"
	ready := true
	if err := s.Store.Ping(r.Context()); err != nil {
		sqlite = err.Error()
		ready = false
	}
	metrics, _ := s.App.Metrics(r.Context())
	s.render(w, r, "health.html", map[string]any{"SQLite": sqlite, "Ready": ready, "Metrics": metrics})
}
