package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
)

type SignatureResult struct {
	Valid         bool
	UsedOldSecret bool
	Missing       bool
}

func VerifySignature(headers http.Header, raw []byte, secret, oldSecret string) SignatureResult {
	sig := headers.Get("X-Forgejo-Signature")
	if sig == "" {
		sig = headers.Get("X-Gitea-Signature")
	}
	if sig == "" {
		return SignatureResult{Missing: true}
	}
	if verifyOne(raw, secret, sig) {
		return SignatureResult{Valid: true}
	}
	if oldSecret != "" && verifyOne(raw, oldSecret, sig) {
		return SignatureResult{Valid: true, UsedOldSecret: true}
	}
	return SignatureResult{}
}

func Sign(raw []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

func verifyOne(raw []byte, secret, provided string) bool {
	if secret == "" || provided == "" {
		return false
	}
	expected := Sign(raw, secret)
	if len(expected) != len(provided) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) == 1
}
