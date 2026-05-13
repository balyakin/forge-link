package adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"forgelink/internal/config"
	"forgelink/internal/events"
)

type Adapter interface {
	Name() string
	ValidateDestination(dest config.Destination) error
	Trigger(ctx context.Context, input TriggerInput) (TriggerResult, error)
}

type TriggerInput struct {
	Event         events.NormalizedEvent
	Destination   config.Destination
	PublicBaseURL string
}

type TriggerResult struct {
	ExternalID      string         `json:"external_id,omitempty"`
	ExternalURL     string         `json:"external_url,omitempty"`
	RequestSummary  map[string]any `json:"request_summary,omitempty"`
	ResponseSummary map[string]any `json:"response_summary,omitempty"`
	StatusSemantics string         `json:"status_semantics"`
}

type ProviderError struct {
	Message     string
	CanRetry    bool
	Request     map[string]any
	Response    map[string]any
}

func (e *ProviderError) Error() string {
	return e.Message
}

func (e *ProviderError) Retryable() bool {
	return e.CanRetry
}

type Registry struct {
	adapters map[string]Adapter
}

func NewRegistry() *Registry {
	r := &Registry{adapters: map[string]Adapter{}}
	r.Register(GenericWebhook{})
	r.Register(Vercel{})
	r.Register(Netlify{})
	r.Register(DigitalOcean{})
	r.Register(Fake{})
	return r
}

func (r *Registry) Register(adapter Adapter) {
	r.adapters[adapter.Name()] = adapter
}

func (r *Registry) Get(name string) (Adapter, bool) {
	a, ok := r.adapters[name]
	return a, ok
}

func envURL(envName string) (string, error) {
	if envName == "" {
		return "", errors.New("missing URL environment variable name")
	}
	raw := os.Getenv(envName)
	if raw == "" {
		return "", fmt.Errorf("missing required environment variable %s", envName)
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("environment variable %s must contain a valid absolute URL", envName)
	}
	return raw, nil
}

func envValue(envName string) (string, error) {
	if envName == "" {
		return "", errors.New("missing environment variable name")
	}
	value := os.Getenv(envName)
	if value == "" {
		return "", fmt.Errorf("missing required environment variable %s", envName)
	}
	return value, nil
}

func httpClient(timeout time.Duration, redirects bool) *http.Client {
	client := &http.Client{Timeout: timeout}
	if !redirects {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	} else {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 {
				return http.ErrUseLastResponse
			}
			return nil
		}
	}
	return client
}

func doJSON(ctx context.Context, client *http.Client, method, targetURL string, headers map[string]string, body any) (TriggerResult, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return TriggerResult{}, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, reader)
	if err != nil {
		return TriggerResult{}, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	reqSummary := map[string]any{"method": method, "url": RedactURL(targetURL)}
	resp, err := client.Do(req)
	if err != nil {
		return TriggerResult{}, &ProviderError{Message: err.Error(), CanRetry: true, Request: reqSummary}
	}
	defer resp.Body.Close()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.Request != nil && resp.Request.URL != nil {
		reqSummary["final_host"] = resp.Request.URL.Host
	}
	respSummary := map[string]any{"status": resp.StatusCode, "body": redactResponseBody(string(snippet)), "final_host": ""}
	if resp.Request != nil && resp.Request.URL != nil {
		respSummary["final_host"] = resp.Request.URL.Host
	}
	result := TriggerResult{
		RequestSummary:  reqSummary,
		ResponseSummary: respSummary,
		StatusSemantics: "trigger_accepted",
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return result, &ProviderError{
			Message:  fmt.Sprintf("HTTP %d from provider", resp.StatusCode),
			CanRetry: resp.StatusCode == 408 || resp.StatusCode == 429 || resp.StatusCode >= 500,
			Request:  reqSummary,
			Response: respSummary,
		}
	}
	return result, nil
}

func redactResponseBody(body string) string {
	lower := strings.ToLower(body)
	if strings.Contains(lower, "token") || strings.Contains(lower, "secret") || strings.Contains(lower, "password") || strings.Contains(lower, "authorization") {
		return "[redacted]"
	}
	return body
}

func RedactURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "redacted_url"
	}
	parsed.User = nil
	if parsed.RawQuery != "" {
		parsed.RawQuery = "redacted=true"
	}
	return parsed.String()
}

func providerDescription(adapter string, success bool) string {
	switch adapter {
	case "vercel_deploy_hook":
		if success {
			return "Trigger accepted by Vercel Deploy Hook"
		}
		return "Vercel Deploy Hook failed"
	case "netlify_build_hook":
		if success {
			return "Trigger accepted by Netlify Build Hook"
		}
		return "Netlify Build Hook failed"
	case "digitalocean_app_platform":
		if success {
			return "Trigger accepted by DigitalOcean App Platform"
		}
		return "DigitalOcean App Platform failed"
	case "generic_webhook":
		if success {
			return "Trigger accepted by Generic Webhook"
		}
		return "Generic Webhook failed"
	default:
		name := strings.ReplaceAll(adapter, "_", " ")
		if success {
			return "Trigger accepted by " + name
		}
		return name + " failed"
	}
}

func SuccessDescription(adapter string) string { return providerDescription(adapter, true) }
func FailureDescription(adapter string) string { return providerDescription(adapter, false) }
