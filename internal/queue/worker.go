package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"forgelink/internal/adapters"
	"forgelink/internal/config"
	"forgelink/internal/domain"
	"forgelink/internal/events"
	"forgelink/internal/forge"
)

type Store interface {
	GetEvent(ctx context.Context, eventID string) (*events.Event, error)
	GetDelivery(ctx context.Context, deliveryID string) (*Delivery, error)
	ListDeliveries(ctx context.Context, filter domain.DeliveryFilter, page domain.Pagination) (domain.DeliveryPage, error)
	AcquireNextDeliveries(ctx context.Context, limit int, now time.Time) ([]*Delivery, error)
	ResetInterruptedRunningDeliveries(ctx context.Context, now time.Time) (int64, error)
	UpdateDeliveryState(ctx context.Context, deliveryID string, transition DeliveryTransition) error
	UpdateDeliveryMetadata(ctx context.Context, deliveryID string, transition DeliveryTransition) error
	AddAttempt(ctx context.Context, attempt *Attempt) error
	UpdateAttempt(ctx context.Context, attempt *Attempt) error
	AddStatusReport(ctx context.Context, report *domain.StatusReport) error
	UpdateStatusReportError(ctx context.Context, id, lastError string) error
	RefreshEventStatusFromDeliveries(ctx context.Context, eventID string) error
	AddAuditEntry(ctx context.Context, entry *domain.AuditEntry) error
}

type Worker struct {
	Config   *config.Config
	Store    Store
	Adapters *adapters.Registry
	Forge    *forge.Client
	Logger   *slog.Logger
}

func (w *Worker) Run(ctx context.Context) error {
	w.resetInterruptedRunningDeliveries(ctx)
	w.resumeDigitalOceanPolling(ctx)
	workCtx, cancelWork := context.WithCancel(context.Background())
	defer cancelWork()
	go func() {
		<-ctx.Done()
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		<-timer.C
		cancelWork()
	}()
	concurrency := w.Config.Queue.WorkerConcurrency
	if concurrency < 1 {
		concurrency = 1
	}
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			w.loop(ctx, workCtx, workerID)
		}(i)
	}
	<-ctx.Done()
	wg.Wait()
	return ctx.Err()
}

func (w *Worker) resetInterruptedRunningDeliveries(ctx context.Context) {
	count, err := w.Store.ResetInterruptedRunningDeliveries(ctx, time.Now().UTC())
	if err != nil {
		w.log().Warn("failed to reset interrupted running deliveries", "error", err)
		return
	}
	if count > 0 {
		_ = w.audit(ctx, "", "system", "worker", "warn", "running_deliveries_returned_to_pending_after_restart", map[string]any{"count": count})
	}
}

func (w *Worker) loop(stopCtx context.Context, workCtx context.Context, workerID int) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stopCtx.Done():
			return
		case <-ticker.C:
			items, err := w.Store.AcquireNextDeliveries(stopCtx, 1, time.Now().UTC())
			if err != nil {
				w.log().Warn("failed to acquire deliveries", "worker", workerID, "error", err)
				continue
			}
			for _, delivery := range items {
				w.processDelivery(workCtx, delivery)
			}
		}
	}
}

func (w *Worker) processDelivery(parent context.Context, delivery *Delivery) {
	event, err := w.Store.GetEvent(parent, delivery.EventID)
	if err != nil {
		w.failRunningDelivery(parent, delivery, "event not found for delivery: "+err.Error(), false, nil, nil)
		return
	}
	repo, ok := config.FindRepo(w.Config, event.RepoConfigID)
	if !ok {
		w.failRunningDelivery(parent, delivery, "repository config no longer exists: "+event.RepoConfigID, false, nil, nil)
		return
	}
	account, _ := config.FindForgeAccount(w.Config, repo.ForgeAccountID)
	_, dest, ok := config.FindDestination(*repo, delivery.DestinationID)
	if !ok || !dest.IsEnabled() {
		w.failRunningDelivery(parent, delivery, "destination config no longer exists or is disabled: "+delivery.DestinationID, false, nil, nil)
		return
	}
	adapter, ok := w.Adapters.Get(dest.Adapter)
	if !ok {
		w.failRunningDelivery(parent, delivery, "adapter not registered: "+dest.Adapter, false, nil, nil)
		return
	}
	attemptNumber := delivery.Attempts + 1
	attempt := &Attempt{
		ID:            events.NewID("att"),
		DeliveryID:    delivery.ID,
		AttemptNumber: attemptNumber,
		StartedAt:     time.Now().UTC(),
		State:         AttemptRunning,
	}
	_ = w.Store.AddAttempt(parent, attempt)
	if dest.SetCommitStatus && event.Normalized.CommitSHA != "" && account != nil {
		w.reportStatus(parent, *account, *repo, event, delivery.ID, *dest, forge.StatusPending, "Trigger pending for "+dest.ID)
	}
	maxSeconds := w.Config.Queue.WorkerMaxDeliverySeconds
	if maxSeconds < 30 {
		maxSeconds = 30
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(maxSeconds)*time.Second)
	defer cancel()
	result, err := adapter.Trigger(ctx, adapters.TriggerInput{
		Event:         event.Normalized,
		Destination:   *dest,
		PublicBaseURL: w.Config.Server.PublicBaseURL,
	})
	finished := time.Now().UTC()
	attempt.FinishedAt = &finished
	if err == nil {
		attempt.State = AttemptSucceeded
		attempt.RequestSummary = result.RequestSummary
		attempt.ResponseSummary = result.ResponseSummary
		_ = w.Store.UpdateAttempt(parent, attempt)
		if shouldPollDigitalOcean(*dest, result) {
			_ = w.Store.UpdateDeliveryMetadata(parent, delivery.ID, DeliveryTransition{
				RequestSummary:  result.RequestSummary,
				ResponseSummary: result.ResponseSummary,
				ExternalID:      result.ExternalID,
			})
			_ = w.audit(parent, event.ID, "system", "worker", "info", "digitalocean_polling_started", map[string]any{"delivery_id": delivery.ID, "external_id": result.ExternalID})
			go w.pollDigitalOceanDelivery(parent, event, delivery.ID, result.ExternalID, *repo, account, *dest, time.Now().UTC())
			return
		}
		_ = w.Store.UpdateDeliveryState(parent, delivery.ID, DeliveryTransition{
			To:              DeliverySucceeded,
			RequestSummary:  result.RequestSummary,
			ResponseSummary: result.ResponseSummary,
			ExternalID:      result.ExternalID,
		})
		if dest.SetCommitStatus && event.Normalized.CommitSHA != "" && account != nil {
			w.reportStatus(parent, *account, *repo, event, delivery.ID, *dest, forge.StatusSuccess, adapters.SuccessDescription(dest.Adapter))
		}
		_ = w.Store.RefreshEventStatusFromDeliveries(parent, event.ID)
		_ = w.audit(parent, event.ID, "system", "worker", "info", "delivery_succeeded", map[string]any{"delivery_id": delivery.ID, "destination_id": delivery.DestinationID})
		return
	}
	if errors.Is(err, context.Canceled) && parent.Err() != nil {
		now := time.Now().UTC()
		attempt.State = AttemptCanceled
		attempt.Error = "delivery interrupted during graceful shutdown"
		_ = w.Store.UpdateAttempt(context.Background(), attempt)
		_ = w.Store.UpdateDeliveryState(context.Background(), delivery.ID, DeliveryTransition{
			To:            DeliveryPending,
			Error:         "delivery interrupted during graceful shutdown",
			NextAttemptAt: &now,
		})
		_ = w.audit(context.Background(), event.ID, "system", "worker", "warn", "delivery_returned_to_pending_on_shutdown", map[string]any{"delivery_id": delivery.ID})
		return
	}
	attempt.State = AttemptFailed
	if errors.Is(err, context.DeadlineExceeded) {
		attempt.State = AttemptTimeout
	}
	attempt.Error = err.Error()
	var perr *adapters.ProviderError
	if ok := asProviderError(err, &perr); ok {
		attempt.RequestSummary = perr.Request
		attempt.ResponseSummary = perr.Response
		result.RequestSummary = perr.Request
		result.ResponseSummary = perr.Response
	}
	_ = w.Store.UpdateAttempt(parent, attempt)
	retryable := IsRetryable(err)
	policy := PolicyFromDestination(*dest)
	if delivery.MaxAttempts > 0 {
		policy.MaxAttempts = delivery.MaxAttempts
	}
	if retryable && attemptNumber < policy.MaxAttempts {
		next := time.Now().UTC().Add(policy.NextDelay(attemptNumber))
		_ = w.Store.UpdateDeliveryState(parent, delivery.ID, DeliveryTransition{
			To:              DeliveryPending,
			Error:           err.Error(),
			NextAttemptAt:   &next,
			RequestSummary:  result.RequestSummary,
			ResponseSummary: result.ResponseSummary,
		})
		_ = w.audit(parent, event.ID, "system", "worker", "warn", "delivery_retry_scheduled", map[string]any{"delivery_id": delivery.ID, "next_attempt_at": events.FormatTime(next), "error": err.Error()})
		return
	}
	state := DeliveryFailed
	if retryable && attemptNumber >= policy.MaxAttempts {
		state = DeliveryDeadLetter
	}
	_ = w.Store.UpdateDeliveryState(parent, delivery.ID, DeliveryTransition{
		To:              state,
		Error:           err.Error(),
		RequestSummary:  result.RequestSummary,
		ResponseSummary: result.ResponseSummary,
	})
	if dest.SetCommitStatus && event.Normalized.CommitSHA != "" && account != nil {
		w.reportStatus(parent, *account, *repo, event, delivery.ID, *dest, forge.StatusFailure, adapters.FailureDescription(dest.Adapter))
	}
	_ = w.Store.RefreshEventStatusFromDeliveries(parent, event.ID)
	_ = w.audit(parent, event.ID, "system", "worker", "error", "delivery_"+state, map[string]any{"delivery_id": delivery.ID, "error": err.Error()})
	if state == DeliveryDeadLetter {
		w.notifyDeadLetter(parent, event, delivery, err.Error())
	}
}

func shouldPollDigitalOcean(dest config.Destination, result adapters.TriggerResult) bool {
	return dest.Adapter == "digitalocean_app_platform" && dest.Poll && result.ExternalID != ""
}

func (w *Worker) resumeDigitalOceanPolling(ctx context.Context) {
	for pageNum := 1; ; pageNum++ {
		page, err := w.Store.ListDeliveries(ctx, domain.DeliveryFilter{Adapter: "digitalocean_app_platform", State: DeliveryRunning}, domain.Pagination{Page: pageNum, Limit: 200})
		if err != nil {
			w.log().Warn("failed to resume DigitalOcean polling", "error", err)
			return
		}
		if len(page.Items) == 0 {
			return
		}
		for _, delivery := range page.Items {
			if delivery.ExternalID == "" {
				continue
			}
			event, err := w.Store.GetEvent(ctx, delivery.EventID)
			if err != nil {
				continue
			}
			repo, ok := config.FindRepo(w.Config, event.RepoConfigID)
			if !ok {
				continue
			}
			account, _ := config.FindForgeAccount(w.Config, repo.ForgeAccountID)
			_, dest, ok := config.FindDestination(*repo, delivery.DestinationID)
			if !ok || !dest.Poll {
				continue
			}
			go w.pollDigitalOceanDelivery(ctx, event, delivery.ID, delivery.ExternalID, *repo, account, *dest, delivery.UpdatedAt)
		}
	}
}

func (w *Worker) pollDigitalOceanDelivery(ctx context.Context, event *events.Event, deliveryID, deploymentID string, repo config.Repository, account *config.ForgeAccount, dest config.Destination, startedAt time.Time) {
	result, err := adapters.PollDigitalOceanDeployment(ctx, dest, deploymentID, startedAt)
	if err == nil {
		_ = w.Store.UpdateDeliveryState(context.Background(), deliveryID, DeliveryTransition{
			To:              DeliverySucceeded,
			RequestSummary:  result.RequestSummary,
			ResponseSummary: result.ResponseSummary,
			ExternalID:      deploymentID,
		})
		if dest.SetCommitStatus && event.Normalized.CommitSHA != "" && account != nil {
			w.reportStatus(context.Background(), *account, repo, event, deliveryID, dest, forge.StatusSuccess, adapters.SuccessDescription(dest.Adapter))
		}
		_ = w.Store.RefreshEventStatusFromDeliveries(context.Background(), event.ID)
		_ = w.audit(context.Background(), event.ID, "system", "worker", "info", "digitalocean_polling_succeeded", map[string]any{"delivery_id": deliveryID, "external_id": deploymentID})
		return
	}
	if errors.Is(err, context.Canceled) {
		_ = w.audit(context.Background(), event.ID, "system", "worker", "warn", "digitalocean_polling_paused", map[string]any{"delivery_id": deliveryID, "external_id": deploymentID})
		return
	}
	var perr *adapters.ProviderError
	if ok := errors.As(err, &perr); ok {
		_ = w.Store.UpdateDeliveryState(context.Background(), deliveryID, DeliveryTransition{
			To:              DeliveryFailed,
			Error:           err.Error(),
			RequestSummary:  perr.Request,
			ResponseSummary: perr.Response,
			ExternalID:      deploymentID,
		})
	} else {
		_ = w.Store.UpdateDeliveryState(context.Background(), deliveryID, DeliveryTransition{To: DeliveryFailed, Error: err.Error(), ExternalID: deploymentID})
	}
	if dest.SetCommitStatus && event.Normalized.CommitSHA != "" && account != nil {
		w.reportStatus(context.Background(), *account, repo, event, deliveryID, dest, forge.StatusFailure, adapters.FailureDescription(dest.Adapter))
	}
	_ = w.Store.RefreshEventStatusFromDeliveries(context.Background(), event.ID)
	_ = w.audit(context.Background(), event.ID, "system", "worker", "error", "digitalocean_polling_failed", map[string]any{"delivery_id": deliveryID, "external_id": deploymentID, "error": err.Error()})
}

func (w *Worker) failRunningDelivery(ctx context.Context, delivery *Delivery, message string, retryable bool, req, resp map[string]any) {
	state := DeliveryFailed
	var next *time.Time
	if retryable {
		state = DeliveryPending
		now := time.Now().UTC()
		next = &now
	}
	_ = w.Store.UpdateDeliveryState(ctx, delivery.ID, DeliveryTransition{To: state, Error: message, NextAttemptAt: next, RequestSummary: req, ResponseSummary: resp})
}

func (w *Worker) reportStatus(ctx context.Context, account config.ForgeAccount, repo config.Repository, event *events.Event, deliveryID string, dest config.Destination, state, description string) {
	target := strings.TrimRight(w.Config.Server.PublicBaseURL, "/") + "/events/" + event.ID
	contextName := dest.StatusContext
	if contextName == "" {
		contextName = "forgelink/" + dest.ID
	}
	report := &domain.StatusReport{
		ID:           events.NewID("sr"),
		EventID:      event.ID,
		DeliveryID:   deliveryID,
		RepoConfigID: repo.ID,
		SHA:          event.Normalized.CommitSHA,
		Context:      contextName,
		State:        state,
		TargetURL:    target,
		Description:  description,
		CreatedAt:    time.Now().UTC(),
	}
	_ = w.Store.AddStatusReport(ctx, report)
	if w.Forge == nil {
		return
	}
	err := w.Forge.CreateStatus(ctx, account, repo, event.Normalized.CommitSHA, forge.StatusRequest{
		State:       state,
		TargetURL:   target,
		Description: description,
		Context:     contextName,
	})
	if err != nil {
		_ = w.Store.UpdateStatusReportError(ctx, report.ID, err.Error())
		w.log().Warn("failed to report commit status", "event_id", event.ID, "delivery_id", deliveryID, "error", err)
	}
}

func (w *Worker) notifyDeadLetter(ctx context.Context, event *events.Event, delivery *Delivery, lastError string) {
	envName := w.Config.Notifications.DeadLetterWebhookURLEnv
	if envName == "" {
		return
	}
	target := os.Getenv(envName)
	if target == "" {
		return
	}
	payload := map[string]any{
		"event_id":       event.ID,
		"delivery_id":    delivery.ID,
		"repo_config_id": event.RepoConfigID,
		"destination_id": delivery.DestinationID,
		"adapter":        delivery.Adapter,
		"last_error":     lastError,
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		_ = w.audit(ctx, event.ID, "system", "worker", "warn", "dead_letter_notification_failed", map[string]any{"error": err.Error()})
		return
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = w.audit(ctx, event.ID, "system", "worker", "warn", "dead_letter_notification_failed", map[string]any{"status": resp.StatusCode})
	}
}

func (w *Worker) audit(ctx context.Context, eventID, actorType, actorID, level, message string, metadata map[string]any) error {
	return w.Store.AddAuditEntry(ctx, &domain.AuditEntry{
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

func (w *Worker) log() *slog.Logger {
	if w.Logger != nil {
		return w.Logger
	}
	return slog.Default()
}

func asProviderError(err error, target **adapters.ProviderError) bool {
	var perr *adapters.ProviderError
	if ok := errors.As(err, &perr); ok {
		*target = perr
		return true
	}
	return false
}

func DescribeDelivery(delivery *Delivery) string {
	return fmt.Sprintf("%s %s/%s state=%s attempts=%d", delivery.ID, delivery.Adapter, delivery.DestinationID, delivery.State, delivery.Attempts)
}
