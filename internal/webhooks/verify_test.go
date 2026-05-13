package webhooks

import (
	"net/http"
	"testing"
)

func TestVerifySignature(t *testing.T) {
	raw := []byte(`{"ok":true}`)
	secret := "secret"
	headers := http.Header{}
	headers.Set("X-Forgejo-Signature", Sign(raw, secret))
	result := VerifySignature(headers, raw, secret, "")
	if !result.Valid || result.Missing {
		t.Fatalf("expected valid signature, got %+v", result)
	}
	headers.Set("X-Forgejo-Signature", "bad")
	if VerifySignature(headers, raw, secret, "").Valid {
		t.Fatal("expected invalid signature")
	}
}
