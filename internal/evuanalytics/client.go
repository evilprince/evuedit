// Package evuanalytics is a read-only client and agent for Google Analytics 4,
// through the Analytics Data API and Admin API. It never creates, changes, or
// deletes anything.
package evuanalytics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	dataBaseURL     = "https://analyticsdata.googleapis.com/v1beta"
	adminBaseURL    = "https://analyticsadmin.googleapis.com/v1beta"
	scope           = "https://www.googleapis.com/auth/analytics.readonly"
	maxResponseSize = 16 << 20
)

// Client sends authenticated requests to the two Analytics APIs.
type Client struct {
	httpClient *http.Client
	dataURL    string
	adminURL   string
}

func env(name string) string { return strings.TrimSpace(os.Getenv(name)) }

// Configured reports whether this process has Analytics credentials, without
// using them.
func Configured() bool {
	return env("GOOGLE_ANALYTICS_ACCESS_TOKEN") != "" ||
		env("GOOGLE_ANALYTICS_CLIENT_ID") != "" && env("GOOGLE_ANALYTICS_CLIENT_SECRET") != "" && env("GOOGLE_ANALYTICS_REFRESH_TOKEN") != ""
}

// NewClientFromEnv uses GOOGLE_ANALYTICS_ACCESS_TOKEN when set, and otherwise
// GOOGLE_ANALYTICS_CLIENT_ID, _CLIENT_SECRET and _REFRESH_TOKEN. Credentials are
// never accepted as command-line flags, because those are visible in the
// process list.
func NewClientFromEnv(ctx context.Context) (*Client, error) {
	if !Configured() {
		return nil, errors.New("set GOOGLE_ANALYTICS_CLIENT_ID, GOOGLE_ANALYTICS_CLIENT_SECRET and GOOGLE_ANALYTICS_REFRESH_TOKEN (or GOOGLE_ANALYTICS_ACCESS_TOKEN)")
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Timeout: 60 * time.Second})
	var httpClient *http.Client
	if token := env("GOOGLE_ANALYTICS_ACCESS_TOKEN"); token != "" {
		httpClient = oauth2.NewClient(ctx, oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token}))
	} else {
		cfg := &oauth2.Config{
			ClientID: env("GOOGLE_ANALYTICS_CLIENT_ID"), ClientSecret: env("GOOGLE_ANALYTICS_CLIENT_SECRET"),
			Endpoint: google.Endpoint, Scopes: []string{scope},
		}
		httpClient = cfg.Client(ctx, &oauth2.Token{RefreshToken: env("GOOGLE_ANALYTICS_REFRESH_TOKEN")})
	}
	return NewClientWithHTTPClient(httpClient, dataBaseURL, adminBaseURL), nil
}

// NewClientWithAccessToken uses a short-lived access token that a trusted
// backend obtained for one user. The server's own account is not involved.
func NewClientWithAccessToken(accessToken string) *Client {
	source := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: accessToken})
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: 60 * time.Second})
	return NewClientWithHTTPClient(oauth2.NewClient(ctx, source), dataBaseURL, adminBaseURL)
}

// NewClientWithHTTPClient supports deterministic tests and custom transports.
func NewClientWithHTTPClient(httpClient *http.Client, dataURL, adminURL string) *Client {
	return &Client{httpClient: httpClient, dataURL: strings.TrimRight(dataURL, "/"), adminURL: strings.TrimRight(adminURL, "/")}
}

func (c *Client) do(ctx context.Context, method, url string, payload, out any) error {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return err
	}
	if len(data) > maxResponseSize {
		return errors.New("Google Analytics response is too large; use a smaller limit")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return apiError(resp.StatusCode, data)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode Google Analytics response: %w", err)
	}
	return nil
}

func apiError(status int, data []byte) error {
	var payload struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	message := strings.TrimSpace(string(data))
	if json.Unmarshal(data, &payload) == nil && payload.Error.Message != "" {
		message = payload.Error.Message
	}
	if len(message) > 500 {
		message = message[:500] + "…"
	}
	hint := ""
	switch status {
	case http.StatusUnauthorized:
		hint = ". The token is invalid or expired"
	case http.StatusForbidden:
		hint = ". Check that the Analytics Data and Admin APIs are enabled, the token has the analytics.readonly scope, and this account can read the property"
	case http.StatusTooManyRequests:
		hint = ". Analytics quota is used up; wait and retry"
	}
	return fmt.Errorf("Google Analytics API error (HTTP %d %s): %s%s", status, payload.Error.Status, message, hint)
}
