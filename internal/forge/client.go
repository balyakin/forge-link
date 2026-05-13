package forge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"forgelink/internal/config"
)

type Client struct {
	http *http.Client
}

func NewClient() *Client {
	return &Client{http: &http.Client{Timeout: 20 * time.Second}}
}

type StatusRequest struct {
	State       string `json:"state"`
	TargetURL   string `json:"target_url,omitempty"`
	Description string `json:"description"`
	Context     string `json:"context"`
}

func (c *Client) CreateStatus(ctx context.Context, account config.ForgeAccount, repo config.Repository, sha string, status StatusRequest) error {
	if account.TokenEnv == "" {
		return fmt.Errorf("forge account %s has no token_env configured", account.ID)
	}
	token := os.Getenv(account.TokenEnv)
	if token == "" {
		return fmt.Errorf("missing required environment variable %s for forge account %s", account.TokenEnv, account.ID)
	}
	raw, _ := json.Marshal(status)
	target := strings.TrimRight(account.BaseURL, "/") + "/api/v1/repos/" + repo.Owner + "/" + repo.Name + "/statuses/" + sha
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "token "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	return fmt.Errorf("Forgejo/Gitea status API returned HTTP %d: %s", resp.StatusCode, string(body))
}
