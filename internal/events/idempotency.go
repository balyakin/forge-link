package events

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
)

func ProviderFromHeaders(h http.Header) string {
	if h.Get("X-Forgejo-Event") != "" || h.Get("X-Forgejo-Delivery") != "" || h.Get("X-Forgejo-Signature") != "" {
		return "forgejo"
	}
	if h.Get("X-Gitea-Event") != "" || h.Get("X-Gitea-Delivery") != "" || h.Get("X-Gitea-Signature") != "" {
		return "gitea"
	}
	return "forgejo"
}

func EventNameFromHeaders(h http.Header) string {
	if v := h.Get("X-Forgejo-Event"); v != "" {
		return v
	}
	return h.Get("X-Gitea-Event")
}

func ProviderDeliveryID(h http.Header, raw []byte) (string, bool) {
	if v := h.Get("X-Forgejo-Delivery"); v != "" {
		return v, true
	}
	if v := h.Get("X-Gitea-Delivery"); v != "" {
		return v, true
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), false
}
