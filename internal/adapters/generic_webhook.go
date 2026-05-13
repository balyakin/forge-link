package adapters

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"forgelink/internal/config"
)

type GenericWebhook struct{}

func (GenericWebhook) Name() string { return "generic_webhook" }

func (GenericWebhook) ValidateDestination(dest config.Destination) error {
	if dest.URLEnv == "" {
		return errors.New("generic_webhook requires url_env")
	}
	return nil
}

func (GenericWebhook) Trigger(ctx context.Context, input TriggerInput) (TriggerResult, error) {
	target, err := envURL(input.Destination.URLEnv)
	if err != nil {
		return TriggerResult{}, err
	}
	method := input.Destination.Method
	if method == "" {
		method = http.MethodPost
	}
	method = strings.ToUpper(method)
	payload := map[string]any{
		"source":         "forgelink",
		"event":          input.Event,
		"destination_id": input.Destination.ID,
	}
	timeout := time.Duration(input.Destination.TimeoutSeconds) * time.Second
	return doJSON(ctx, httpClient(timeout, false), method, target, input.Destination.Headers, payload)
}
