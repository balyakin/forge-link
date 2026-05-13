package adapters

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"forgelink/internal/config"
)

var DigitalOceanBaseURL = "https://api.digitalocean.com"

type DigitalOcean struct{}

func (DigitalOcean) Name() string { return "digitalocean_app_platform" }

func (DigitalOcean) ValidateDestination(dest config.Destination) error {
	if dest.AppIDEnv == "" || dest.TokenEnv == "" {
		return errors.New("digitalocean_app_platform requires app_id_env and token_env")
	}
	return nil
}

func (DigitalOcean) Trigger(ctx context.Context, input TriggerInput) (TriggerResult, error) {
	appID, err := envValue(input.Destination.AppIDEnv)
	if err != nil {
		return TriggerResult{}, err
	}
	token, err := envValue(input.Destination.TokenEnv)
	if err != nil {
		return TriggerResult{}, err
	}
	target := strings.TrimRight(DigitalOceanBaseURL, "/") + "/v2/apps/" + appID + "/deployments"
	headers := map[string]string{"Authorization": "Bearer " + token}
	body := map[string]any{"force_build": input.Destination.ForceBuild}
	client := httpClient(time.Duration(input.Destination.TimeoutSeconds)*time.Second, true)
	result, err := doJSON(ctx, client, http.MethodPost, target, headers, body)
	reqSummary := result.RequestSummary
	if reqSummary == nil {
		reqSummary = map[string]any{}
	}
	reqSummary["method"] = http.MethodPost
	reqSummary["url"] = RedactURL(target)
	reqSummary["authorization"] = "Bearer redacted"
	result.RequestSummary = reqSummary
	if err != nil {
		var perr *ProviderError
		if errors.As(err, &perr) {
			perr.Request = reqSummary
		}
		return result, err
	}
	deploymentID := extractDeploymentID(result.ResponseSummary)
	result.ExternalID = deploymentID
	if input.Destination.Poll && deploymentID != "" {
		result.StatusSemantics = "polling_started"
		result.ResponseSummary["polling_started"] = true
		return result, nil
	}
	result.StatusSemantics = "trigger_accepted"
	return result, nil
}

func extractDeploymentID(summary map[string]any) string {
	body, _ := summary["body"].(string)
	var parsed struct {
		Deployment struct {
			ID string `json:"id"`
		} `json:"deployment"`
	}
	_ = json.Unmarshal([]byte(body), &parsed)
	return parsed.Deployment.ID
}

func PollDigitalOceanDeployment(ctx context.Context, dest config.Destination, deploymentID string, startedAt time.Time) (TriggerResult, error) {
	appID, err := envValue(dest.AppIDEnv)
	if err != nil {
		return TriggerResult{}, err
	}
	token, err := envValue(dest.TokenEnv)
	if err != nil {
		return TriggerResult{}, err
	}
	client := httpClient(time.Duration(dest.TimeoutSeconds)*time.Second, true)
	target := strings.TrimRight(DigitalOceanBaseURL, "/") + "/v2/apps/" + appID + "/deployments/" + deploymentID
	result := TriggerResult{
		ExternalID:      deploymentID,
		RequestSummary:  map[string]any{"method": http.MethodGet, "url": RedactURL(target), "authorization": "Bearer redacted"},
		ResponseSummary: map[string]any{},
		StatusSemantics: "deployment_result",
	}
	deadline := startedAt.Add(time.Duration(dest.PollTimeoutSecond) * time.Second)
	if deadline.Before(time.Now()) {
		deadline = time.Now()
	}
	interval := time.Duration(dest.PollIntervalSecond) * time.Second
	for {
		if time.Now().After(deadline) {
			result.ResponseSummary["poll_timeout"] = true
			return result, &ProviderError{Message: "DigitalOcean deployment polling timed out", CanRetry: false, Request: result.RequestSummary, Response: result.ResponseSummary}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return result, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			return result, &ProviderError{Message: err.Error(), CanRetry: true, Request: map[string]any{"method": "GET", "url": RedactURL(target)}, Response: result.ResponseSummary}
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		var parsed struct {
			Deployment struct {
				Phase string `json:"phase"`
			} `json:"deployment"`
		}
		_ = json.Unmarshal(body, &parsed)
		phase := parsed.Deployment.Phase
		result.ResponseSummary["last_phase"] = phase
		switch phase {
		case "ACTIVE":
			result.StatusSemantics = "deployment_result"
			return result, nil
		case "ERROR", "CANCELED":
			return result, &ProviderError{Message: fmt.Sprintf("DigitalOcean deployment ended with phase %s", phase), CanRetry: false, Request: result.RequestSummary, Response: result.ResponseSummary}
		case "PENDING_BUILD", "BUILDING", "PENDING_DEPLOY", "DEPLOYING", "":
			select {
			case <-ctx.Done():
				return result, ctx.Err()
			case <-time.After(interval):
			}
		default:
			result.ResponseSummary["unknown_do_phase"] = phase
			select {
			case <-ctx.Done():
				return result, ctx.Err()
			case <-time.After(interval):
			}
		}
	}
}
