package adapters

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"forgelink/internal/config"
)

func TestVercelAdapterPostsHook(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s", r.Method)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	t.Setenv("VERCEL_HOOK", srv.URL)
	result, err := (Vercel{}).Trigger(context.Background(), TriggerInput{Destination: config.Destination{ID: "vercel", HookURLEnv: "VERCEL_HOOK", TimeoutSeconds: 5}})
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("server was not called")
	}
	if result.StatusSemantics != "trigger_accepted" {
		t.Fatalf("unexpected semantics %s", result.StatusSemantics)
	}
}

func TestDigitalOceanRequest(t *testing.T) {
	var auth string
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		path = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"deployment":{"id":"dep1"}}`))
	}))
	defer srv.Close()
	old := DigitalOceanBaseURL
	DigitalOceanBaseURL = srv.URL
	defer func() { DigitalOceanBaseURL = old }()
	t.Setenv("DO_APP_ID", "app1")
	t.Setenv("DO_TOKEN", "token1")
	_, err := (DigitalOcean{}).Trigger(context.Background(), TriggerInput{Destination: config.Destination{ID: "do", AppIDEnv: "DO_APP_ID", TokenEnv: "DO_TOKEN", TimeoutSeconds: 5, ForceBuild: true}})
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer token1" {
		t.Fatalf("bad auth %q", auth)
	}
	if path != "/v2/apps/app1/deployments" {
		t.Fatalf("bad path %s", path)
	}
}
