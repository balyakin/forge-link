package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"forgelink/internal/adapters"
	"forgelink/internal/config"
	"forgelink/internal/db"
	"forgelink/internal/events"
	"forgelink/internal/forge"
	"forgelink/internal/queue"
	"forgelink/internal/webhooks"
)

type WebhookProcessor interface {
	ProcessPayload(ctx context.Context, repoConfigID string, headers http.Header, rawPayload []byte, sourceIP string, requestID string) (WebhookResult, error)
}

type DeliveryRunner interface {
	Run(ctx context.Context) error
	TriggerManualReplay(ctx context.Context, deliveryID string, actor AuditActor, confirm bool) (*queue.Delivery, error)
}

type AuditActor struct {
	Type     string         `json:"type"`
	ID       string         `json:"id"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

type WebhookResult struct {
	Status     string   `json:"status"`
	EventID    string   `json:"event_id,omitempty"`
	Deliveries []string `json:"deliveries,omitempty"`
	Reason     string   `json:"reason,omitempty"`
	MatchedRules []string `json:"matched_rules,omitempty"`
}

type Error struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Status  int            `json:"-"`
	Details map[string]any `json:"details,omitempty"`
}

func (e *Error) Error() string {
	return e.Message
}

func NewError(code, message string, status int, details map[string]any) *Error {
	return &Error{Code: code, Message: message, Status: status, Details: details}
}

type App struct {
	Config   *config.Config
	Store    *db.Store
	Adapters *adapters.Registry
	Forge    *forge.Client
	Logger   *slog.Logger
	Started  time.Time
}

func New(cfg *config.Config, store *db.Store, logger *slog.Logger) *App {
	return &App{
		Config:   cfg,
		Store:    store,
		Adapters: adapters.NewRegistry(),
		Forge:    forge.NewClient(),
		Logger:   logger,
		Started:  time.Now().UTC(),
	}
}

func (a *App) Run(ctx context.Context) error {
	go a.pruneLoop(ctx)
	worker := &queue.Worker{
		Config:   a.Config,
		Store:    a.Store,
		Adapters: a.Adapters,
		Forge:    a.Forge,
		Logger:   a.log(),
	}
	return worker.Run(ctx)
}

func (a *App) pruneLoop(ctx context.Context) {
	retentionDays := a.Config.Storage.RetentionDaysValue()
	if retentionDays == 0 {
		return
	}
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cutoff := time.Now().UTC().AddDate(0, 0, -retentionDays)
			if _, err := a.Store.Prune(ctx, cutoff, false); err != nil {
				a.log().Warn("retention prune failed", "error", err)
			}
		}
	}
}

func (a *App) ProcessPayload(ctx context.Context, repoConfigID string, headers http.Header, rawPayload []byte, sourceIP string, requestID string) (WebhookResult, error) {
	repo, ok := config.FindRepo(a.Config, repoConfigID)
	if !ok {
		return WebhookResult{}, NewError("invalid_request", "Unknown repository config "+repoConfigID+".", http.StatusBadRequest, map[string]any{"repo_config_id": repoConfigID})
	}
	account, ok := config.FindForgeAccount(a.Config, repo.ForgeAccountID)
	if !ok {
		return WebhookResult{}, NewError("invalid_request", "Repository "+repo.ID+" references unknown forge account.", http.StatusBadRequest, map[string]any{"repo_config_id": repo.ID})
	}
	provider := events.ProviderFromHeaders(headers)
	headerEvent := events.EventNameFromHeaders(headers)
	deliveryID, deliveryHeaderPresent := events.ProviderDeliveryID(headers, rawPayload)
	if a.Config.Security.SignaturesRequired() {
		secret := os.Getenv(repo.WebhookSecretEnv)
		oldSecret := ""
		if repo.WebhookSecretOldEnv != "" {
			oldSecret = os.Getenv(repo.WebhookSecretOldEnv)
		}
		result := webhooks.VerifySignature(headers, rawPayload, secret, oldSecret)
		if result.Missing {
			return WebhookResult{}, NewError("invalid_signature", "Missing Forgejo/Gitea webhook signature.", http.StatusUnauthorized, map[string]any{"repo_config_id": repo.ID})
		}
		if !result.Valid {
			return WebhookResult{}, NewError("invalid_signature", "Invalid Forgejo webhook signature.", http.StatusUnauthorized, map[string]any{"repo_config_id": repo.ID})
		}
		if result.UsedOldSecret {
			_ = a.audit(ctx, "", "webhook", sourceIP, "warn", "webhook_secret_old_used", map[string]any{"repo_config_id": repo.ID, "request_id": requestID})
		}
	}
	if existing, err := a.Store.GetEventByDeliveryKey(ctx, provider, deliveryID); err == nil {
		return WebhookResult{Status: "duplicate_ignored", EventID: existing.ID}, nil
	} else if !errors.Is(err, db.ErrNotFound) {
		return WebhookResult{}, NewError("service_unavailable", "SQLite could not check webhook idempotency.", http.StatusServiceUnavailable, nil)
	}
	eventID := events.NewID("evt")
	normalized, warnings, err := events.Normalize(provider, deliveryID, headerEvent, rawPayload, eventID)
	if err != nil {
		if strings.Contains(err.Error(), "repository owner/name cannot be determined") {
			failed := events.NormalizedEvent{
				ID:                 eventID,
				Provider:           provider,
				ProviderDeliveryID: deliveryID,
				EventName:          headerEvent,
			}
			event := a.newEvent(repo, account, provider, deliveryID, failed, headers, rawPayload, events.StatusFailed)
			_ = a.Store.CreateEvent(ctx, event)
			_ = a.audit(ctx, event.ID, "webhook", sourceIP, "warn", "invalid_repository_identity", map[string]any{"repo_config_id": repo.ID, "request_id": requestID})
		}
		return WebhookResult{}, NewError("invalid_request", err.Error(), http.StatusBadRequest, map[string]any{"repo_config_id": repo.ID})
	}
	if normalized.Repo.Owner != repo.Owner || normalized.Repo.Name != repo.Name {
		event := a.newEvent(repo, account, provider, deliveryID, normalized, headers, rawPayload, events.StatusFailed)
		_ = a.Store.CreateEvent(ctx, event)
		_ = a.audit(ctx, event.ID, "webhook", sourceIP, "warn", "repository_mismatch", map[string]any{"payload_repo": normalized.Repo.FullName, "configured_repo": repo.Owner + "/" + repo.Name, "request_id": requestID})
		return WebhookResult{}, NewError("invalid_request", "Webhook repository does not match repository config.", http.StatusBadRequest, map[string]any{"repo_config_id": repo.ID})
	}
	status := events.StatusReceived
	if normalized.EventName == "ping" || len(warnings) > 0 && warnings[0] == "unknown_event_type" {
		status = events.StatusIgnored
	}
	event := a.newEvent(repo, account, provider, deliveryID, normalized, headers, rawPayload, status)
	if err := a.Store.CreateEvent(ctx, event); err != nil {
		if errors.Is(err, db.ErrDuplicate) {
			existing, _ := a.Store.GetEventByDeliveryKey(ctx, provider, deliveryID)
			result := WebhookResult{Status: "duplicate_ignored"}
			if existing != nil {
				result.EventID = existing.ID
			}
			return result, nil
		}
		return WebhookResult{}, NewError("service_unavailable", "SQLite could not store webhook event.", http.StatusServiceUnavailable, nil)
	}
	metadata := map[string]any{"repo_config_id": repo.ID, "request_id": requestID, "source_ip": sourceIP}
	if !deliveryHeaderPresent {
		_ = a.audit(ctx, event.ID, "webhook", sourceIP, "warn", "missing_delivery_header", metadata)
	}
	for _, warning := range warnings {
		_ = a.audit(ctx, event.ID, "webhook", sourceIP, "warn", warning, metadata)
	}
	if normalized.EventName == "ping" {
		_ = a.audit(ctx, event.ID, "webhook", sourceIP, "info", "ping_ignored", metadata)
		return WebhookResult{Status: "ignored", EventID: event.ID, Reason: "ping"}, nil
	}
	if len(warnings) > 0 && warnings[0] == "unknown_event_type" {
		_ = a.audit(ctx, event.ID, "webhook", sourceIP, "warn", "unknown_event_type", metadata)
		return WebhookResult{Status: "ignored", EventID: event.ID, Reason: "unknown_event_type"}, nil
	}
	deliveries, matchedRules := a.matchDeliveries(ctx, event, *repo, requestID)
	if len(deliveries) == 0 {
		_ = a.Store.UpdateEventStatus(ctx, event.ID, events.StatusIgnored)
		_ = a.audit(ctx, event.ID, "webhook", sourceIP, "info", "no_matching_rule", metadata)
		return WebhookResult{Status: "ignored", EventID: event.ID, Reason: "no_matching_rule"}, nil
	}
	if err := a.Store.EnqueueDeliveries(ctx, deliveries); err != nil {
		_ = a.Store.UpdateEventStatus(ctx, event.ID, events.StatusFailed)
		return WebhookResult{}, NewError("service_unavailable", "SQLite could not enqueue deliveries.", http.StatusServiceUnavailable, nil)
	}
	_ = a.Store.UpdateEventStatus(ctx, event.ID, events.StatusDispatching)
	ids := make([]string, 0, len(deliveries))
	for _, d := range deliveries {
		ids = append(ids, d.ID)
	}
	_ = a.audit(ctx, event.ID, "webhook", sourceIP, "info", "deliveries_enqueued", map[string]any{"delivery_ids": ids, "matched_rules": matchedRules, "request_id": requestID})
	return WebhookResult{Status: "accepted", EventID: event.ID, Deliveries: ids, MatchedRules: matchedRules}, nil
}

func (a *App) newEvent(repo *config.Repository, account *config.ForgeAccount, provider, deliveryID string, normalized events.NormalizedEvent, headers http.Header, rawPayload []byte, status string) *events.Event {
	raw := rawPayload
	if !a.Config.Security.RawPayloadsStored() {
		raw = []byte("{}")
	}
	return &events.Event{
		ID:                 normalized.ID,
		RepoConfigID:       repo.ID,
		ForgeAccountID:     account.ID,
		Provider:           provider,
		ProviderDeliveryID: deliveryID,
		EventName:          normalized.EventName,
		ReceivedAt:         time.Now().UTC(),
		Normalized:         normalized,
		RawHeaders:         map[string][]string(headers),
		RawPayload:         raw,
		Status:             status,
	}
}

func (a *App) matchDeliveries(ctx context.Context, event *events.Event, repo config.Repository, requestID string) ([]*queue.Delivery, []string) {
	now := time.Now().UTC()
	out := []*queue.Delivery{}
	matched := []string{}
	for _, rule := range repo.Rules {
		result := events.MatchRule(event.Normalized, rule)
		for _, warning := range result.Warnings {
			_ = a.audit(ctx, event.ID, "system", "rule_engine", "warn", warning, map[string]any{"rule_id": rule.ID, "request_id": requestID})
		}
		if !result.Matched {
			continue
		}
		matched = append(matched, rule.ID)
		for _, dest := range rule.Destinations {
			if !dest.IsEnabled() {
				continue
			}
			out = append(out, &queue.Delivery{
				ID:            events.NewID("del"),
				EventID:       event.ID,
				DestinationID: dest.ID,
				Adapter:       dest.Adapter,
				State:         queue.DeliveryPending,
				MaxAttempts:   dest.MaxAttempts,
				CreatedAt:     now,
				UpdatedAt:     now,
				RequestSummary: map[string]any{"rule_id": rule.ID},
			})
		}
	}
	return out, matched
}

func (a *App) TriggerManualReplay(ctx context.Context, deliveryID string, actor AuditActor, confirm bool) (*queue.Delivery, error) {
	if !confirm {
		return nil, NewError("invalid_request", "Manual replay requires --confirm or an explicit confirm=true request.", http.StatusBadRequest, map[string]any{"delivery_id": deliveryID})
	}
	original, err := a.Store.GetDelivery(ctx, deliveryID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, NewError("not_found", "Delivery "+deliveryID+" was not found.", http.StatusNotFound, nil)
		}
		return nil, err
	}
	switch original.State {
	case queue.DeliveryFailed, queue.DeliveryDeadLetter, queue.DeliverySucceeded:
	default:
		return nil, NewError("invalid_request", "Only failed, dead-letter and succeeded deliveries can be replayed.", http.StatusBadRequest, map[string]any{"state": original.State})
	}
	event, err := a.Store.GetEvent(ctx, original.EventID)
	if err != nil {
		return nil, err
	}
	repo, ok := config.FindRepo(a.Config, event.RepoConfigID)
	if !ok {
		return nil, NewError("invalid_request", "Repository config no longer exists for replay.", http.StatusBadRequest, nil)
	}
	_, dest, ok := config.FindDestination(*repo, original.DestinationID)
	if !ok {
		return nil, NewError("invalid_request", "Destination config no longer exists for replay.", http.StatusBadRequest, nil)
	}
	now := time.Now().UTC()
	replay := &queue.Delivery{
		ID:                 events.NewID("del"),
		EventID:            original.EventID,
		ReplayOfDeliveryID: original.ID,
		DestinationID:      original.DestinationID,
		Adapter:            dest.Adapter,
		State:              queue.DeliveryPending,
		MaxAttempts:        dest.MaxAttempts,
		CreatedAt:          now,
		UpdatedAt:          now,
		RequestSummary:     map[string]any{"manual_replay": true},
	}
	if err := a.Store.EnqueueDeliveries(ctx, []*queue.Delivery{replay}); err != nil {
		return nil, err
	}
	_ = a.Store.UpdateEventStatus(ctx, event.ID, events.StatusDispatching)
	if actor.Type == "" {
		actor.Type = "api"
	}
	if actor.ID == "" {
		actor.ID = "local"
	}
	metadata := map[string]any{"original_delivery_id": original.ID, "replay_delivery_id": replay.ID}
	for key, value := range actor.Metadata {
		metadata[key] = value
	}
	_ = a.audit(ctx, event.ID, actor.Type, actor.ID, "info", "delivery_replayed", metadata)
	return replay, nil
}

func (a *App) audit(ctx context.Context, eventID, actorType, actorID, level, message string, metadata map[string]any) error {
	if actorType == "" {
		actorType = "system"
	}
	if actorID == "" {
		actorID = "system"
	}
	return a.Store.AddAuditEntry(ctx, &db.AuditEntry{
		ID:        events.NewID("aud"),
		EventID:   eventID,
		ActorType: actorType,
		ActorID:   actorID,
		Level:     level,
		Message:   message,
		Metadata:  metadata,
		CreatedAt: time.Now().UTC(),
	})
}

func (a *App) Metrics(ctx context.Context) (map[string]any, error) {
	m, err := a.Store.Metrics(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"events_total":           m.EventsTotal,
		"deliveries_pending":     m.DeliveriesPending,
		"deliveries_running":     m.DeliveriesRunning,
		"deliveries_failed":      m.DeliveriesFailed,
		"deliveries_dead_letter": m.DeliveriesDeadLetter,
		"queue_depth":            m.QueueDepth,
		"uptime_seconds":         int64(time.Since(a.Started).Seconds()),
	}, nil
}

func (a *App) PrometheusMetrics(ctx context.Context) (string, error) {
	m, err := a.Metrics(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	descriptions := map[string]string{
		"events_total":           "Total number of webhook events stored by ForgeLink.",
		"deliveries_pending":     "Number of pending deliveries.",
		"deliveries_running":     "Number of running deliveries.",
		"deliveries_failed":      "Number of failed deliveries.",
		"deliveries_dead_letter": "Number of dead-letter deliveries.",
		"queue_depth":            "Number of pending plus running deliveries.",
		"uptime_seconds":         "Process uptime in seconds.",
	}
	for _, key := range []string{"events_total", "deliveries_pending", "deliveries_running", "deliveries_failed", "deliveries_dead_letter", "queue_depth", "uptime_seconds"} {
		metricType := "gauge"
		if key == "events_total" {
			metricType = "counter"
		}
		fmt.Fprintf(&b, "# HELP forgelink_%s %s\n# TYPE forgelink_%s %s\nforgelink_%s %v\n", key, descriptions[key], key, metricType, key, m[key])
	}
	return b.String(), nil
}

func (a *App) log() *slog.Logger {
	if a.Logger != nil {
		return a.Logger
	}
	return slog.Default()
}
