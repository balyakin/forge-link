package adapters

import (
	"context"
	"errors"
	"net/http"
	"time"

	"forgelink/internal/config"
)

type Netlify struct{}

func (Netlify) Name() string { return "netlify_build_hook" }

func (Netlify) ValidateDestination(dest config.Destination) error {
	if dest.HookURLEnv == "" {
		return errors.New("netlify_build_hook requires hook_url_env")
	}
	return nil
}

func (Netlify) Trigger(ctx context.Context, input TriggerInput) (TriggerResult, error) {
	target, err := envURL(input.Destination.HookURLEnv)
	if err != nil {
		return TriggerResult{}, err
	}
	timeout := time.Duration(input.Destination.TimeoutSeconds) * time.Second
	result, err := doJSON(ctx, httpClient(timeout, true), http.MethodPost, target, nil, nil)
	result.StatusSemantics = "trigger_accepted"
	return result, err
}
