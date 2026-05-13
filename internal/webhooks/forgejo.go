package webhooks

import "net/http"

func EventHeader(headers http.Header) string {
	if v := headers.Get("X-Forgejo-Event"); v != "" {
		return v
	}
	return headers.Get("X-Gitea-Event")
}
