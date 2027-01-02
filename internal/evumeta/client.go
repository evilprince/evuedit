// Package evumeta is a read-only client and agent for the Meta (Facebook and
// Instagram) Marketing API. It never creates, changes, or deletes anything.
package evumeta

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultAPIVersion is the Graph API version used unless META_API_VERSION says otherwise.
const DefaultAPIVersion = "v26.0"

const (
	graphHost       = "https://graph.facebook.com"
	maxResponseSize = 16 << 20
	maxRetries      = 3
)

var (
	versionPattern = regexp.MustCompile(`^v[0-9]{2}\.[0-9]$`)
	pathPattern    = regexp.MustCompile(`^[A-Za-z0-9_]+(/[A-Za-z0-9_]+)*$`)
)

// Client sends authenticated, read-only GET requests to the Graph API.
type Client struct {
	httpClient *http.Client
	baseURL    string
	token      string
	appSecret  string
	backoff    time.Duration
}

// Configured reports whether META_ACCESS_TOKEN is set, without reading its value.
func Configured() bool { return strings.TrimSpace(os.Getenv("META_ACCESS_TOKEN")) != "" }

// NewClientFromEnv reads META_ACCESS_TOKEN (required), META_APP_SECRET (optional,
// enables appsecret_proof) and META_API_VERSION (optional). Credentials are never
// accepted as command-line flags, because those are visible in the process list.
func NewClientFromEnv() (*Client, error) {
	token := strings.TrimSpace(os.Getenv("META_ACCESS_TOKEN"))
	if token == "" {
		return nil, errors.New("set META_ACCESS_TOKEN to a Meta access token with the ads_read permission")
	}
	version := strings.TrimSpace(os.Getenv("META_API_VERSION"))
	if version == "" {
		version = DefaultAPIVersion
	}
	if !versionPattern.MatchString(version) {
		return nil, fmt.Errorf("META_API_VERSION %q is not a Graph API version such as %s", version, DefaultAPIVersion)
	}
	c := NewClientWithHTTPClient(&http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		graphHost+"/"+version, token, strings.TrimSpace(os.Getenv("META_APP_SECRET")))
	return c, nil
}

// NewClientWithAccessToken uses an access token that a trusted backend holds
// for one user. The server's own token and app secret are not involved.
func NewClientWithAccessToken(token string) *Client {
	return NewClientWithHTTPClient(&http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		graphHost+"/"+DefaultAPIVersion, token, "")
}

// NewClientWithHTTPClient supports deterministic tests and custom transports.
func NewClientWithHTTPClient(httpClient *http.Client, baseURL, token, appSecret string) *Client {
	return &Client{httpClient: httpClient, baseURL: strings.TrimRight(baseURL, "/"), token: token, appSecret: appSecret, backoff: time.Second}
}

// APIError is an error response from the Graph API.
type APIError struct {
	Status  int
	Message string
	Type    string
	Code    int
	Subcode int
	TraceID string
}

func (e *APIError) Error() string {
	text := fmt.Sprintf("Meta API error (HTTP %d, code %d", e.Status, e.Code)
	if e.Subcode != 0 {
		text += fmt.Sprintf(", subcode %d", e.Subcode)
	}
	text += "): " + e.Message
	switch {
	case e.Code == 190:
		text += ". The access token is invalid or expired: create a new long-lived or system-user token and update META_ACCESS_TOKEN"
	case e.Code == 10 || (e.Code >= 200 && e.Code <= 299):
		text += ". The token lacks a required permission (ads_read is needed) or access to this object"
	case retryable(e.Status, e.Code):
		text += ". Meta is rate limiting this app or account; wait and retry"
	}
	if e.TraceID != "" {
		text += " [fbtrace_id " + e.TraceID + "]"
	}
	return text
}

func retryable(status, code int) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	switch code {
	case 1, 2, 4, 17, 32, 341, 613:
		return true
	}
	return code >= 80000 && code <= 80014
}

// Get performs one validated GET and returns the sanitized JSON body. The
// access token and any paging URLs are removed so the result is safe to hand to
// a language model.
func (c *Client) Get(ctx context.Context, path string, params url.Values) (json.RawMessage, error) {
	if !pathPattern.MatchString(path) {
		return nil, fmt.Errorf("invalid Graph API path %q", path)
	}
	query := url.Values{}
	for key, values := range params {
		for _, value := range values {
			query.Add(key, value)
		}
	}
	query.Set("access_token", c.token)
	if c.appSecret != "" {
		mac := hmac.New(sha256.New, []byte(c.appSecret))
		mac.Write([]byte(c.token))
		query.Set("appsecret_proof", hex.EncodeToString(mac.Sum(nil)))
	}
	endpoint := c.baseURL + "/" + path + "?" + query.Encode()

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		body, status, retryAfter, err := c.once(ctx, endpoint)
		if err == nil && status >= 200 && status < 300 {
			return c.sanitize(body)
		}
		if err == nil {
			err = c.apiError(status, body)
		}
		lastErr = err
		var apiErr *APIError
		transient := !errors.As(err, &apiErr)
		if apiErr != nil {
			transient = retryable(apiErr.Status, apiErr.Code)
		}
		if !transient || attempt == maxRetries || ctx.Err() != nil {
			break
		}
		wait := c.backoff << attempt
		if retryAfter > 0 && retryAfter < 30*time.Second {
			wait = retryAfter
		}
		if wait > 20*time.Second {
			wait = 20 * time.Second
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil, lastErr
}

func (c *Client) once(ctx context.Context, endpoint string) ([]byte, int, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, 0, errors.New(c.redact(err.Error()))
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, 0, ctx.Err()
		}
		return nil, 0, 0, errors.New(c.redact(err.Error()))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, 0, 0, errors.New(c.redact(err.Error()))
	}
	if len(data) > maxResponseSize {
		return nil, 0, 0, fmt.Errorf("Meta API response is larger than %d MB; request fewer fields or a smaller limit", maxResponseSize>>20)
	}
	var retryAfter time.Duration
	if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
		retryAfter = time.Duration(seconds) * time.Second
	}
	return data, resp.StatusCode, retryAfter, nil
}

func (c *Client) apiError(status int, body []byte) error {
	var payload struct {
		Error struct {
			Message      string `json:"message"`
			Type         string `json:"type"`
			Code         int    `json:"code"`
			ErrorSubcode int    `json:"error_subcode"`
			TraceID      string `json:"fbtrace_id"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &payload) != nil || payload.Error.Message == "" {
		text := strings.TrimSpace(string(body))
		if len(text) > 300 {
			text = text[:300] + "…"
		}
		return &APIError{Status: status, Message: c.redact(text)}
	}
	return &APIError{Status: status, Message: c.redact(payload.Error.Message), Type: payload.Error.Type,
		Code: payload.Error.Code, Subcode: payload.Error.ErrorSubcode, TraceID: payload.Error.TraceID}
}

func (c *Client) redact(text string) string {
	for _, secret := range []string{c.token, c.appSecret} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "***REDACTED***")
		}
	}
	return text
}

// sanitize removes paging URLs (which embed the access token), replacing them
// with a hasNextPage flag so callers page with the cursor in paging.cursors.after,
// and masks the token if it appears anywhere else in the response.
func (c *Client) sanitize(body []byte) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("decode Meta API response: %w", err)
	}
	encoded, err := json.Marshal(c.scrub(value))
	if err != nil {
		return nil, err
	}
	return encoded, nil
}

func (c *Client) scrub(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		if paging, ok := typed["paging"].(map[string]any); ok {
			if _, hasNext := paging["next"]; hasNext {
				paging["hasNextPage"] = true
			}
			delete(paging, "next")
			delete(paging, "previous")
		}
		for key, item := range typed {
			typed[key] = c.scrub(item)
		}
		return typed
	case []any:
		for i, item := range typed {
			typed[i] = c.scrub(item)
		}
		return typed
	case string:
		return c.redact(typed)
	default:
		return value
	}
}
