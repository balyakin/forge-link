package events

import "testing"

func TestNormalizePush(t *testing.T) {
	raw := []byte(`{
	  "ref":"refs/heads/main",
	  "before":"a",
	  "after":"b",
	  "repository":{"full_name":"acme/site","html_url":"https://git/acme/site","default_branch":"main"},
	  "sender":{"login":"alice","email":"alice@example.com"},
	  "commits":[{"added":["a.go"],"removed":[],"modified":["b.go"]}]
	}`)
	ev, warnings, err := Normalize("forgejo", "d1", "push", raw, "evt_1")
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if ev.Branch != "main" || ev.CommitSHA != "b" {
		t.Fatalf("bad normalized push: %+v", ev)
	}
	if len(ev.ChangedPaths) != 2 {
		t.Fatalf("expected changed paths, got %v", ev.ChangedPaths)
	}
}

func TestNormalizeTagPush(t *testing.T) {
	raw := []byte(`{
	  "ref":"refs/tags/v1.0.0",
	  "after":"b",
	  "repository":{"full_name":"acme/site"},
	  "sender":{"login":"alice"}
	}`)
	ev, _, err := Normalize("forgejo", "d1", "push", raw, "evt_1")
	if err != nil {
		t.Fatal(err)
	}
	if ev.EventName != "tag_push" || ev.Tag != "v1.0.0" {
		t.Fatalf("bad tag event: %+v", ev)
	}
}

func FuzzForgejoWebhook(f *testing.F) {
	f.Add([]byte(`{"ref":"refs/heads/main","after":"b","repository":{"full_name":"acme/site"},"sender":{"login":"alice"}}`), "push")
	f.Add([]byte(`{"ref":"refs/tags/v1.0.0","after":"b","repository":{"full_name":"acme/site"},"sender":{"login":"alice"}}`), "push")
	f.Add([]byte(`{"repository":{"full_name":"acme/site"},"sender":{"login":"alice"},"pull_request":{"number":1,"head":{"sha":"b","ref":"feature"},"base":{"ref":"main"}}}`), "pull_request")
	f.Add([]byte(`{"repository":{"full_name":"acme/site"},"sender":{"login":"alice"}}`), "ping")
	f.Add([]byte(`{"repository":{"full_name":"acme/site"},"sender":{"login":"alice"}}`), "repository")
	f.Add([]byte(`{`), "push")
	f.Fuzz(func(t *testing.T, raw []byte, eventName string) {
		_, _, _ = Normalize("forgejo", "delivery", eventName, raw, "evt_fuzz")
	})
}
