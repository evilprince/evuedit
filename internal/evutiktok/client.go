// Package evutiktok is a read-only client and agent for the TikTok Business
// (Marketing) API. It never creates, changes, or deletes anything.
//
// The request shapes, metric and dimension rules follow the public TikTok API
// documentation as summarized by the Apache-2.0 getmcpads-com/tiktok-ads-mcp-server
// project; see NOTICE.md in this directory.
package evutiktok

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
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	apiBase         = "https://business-api.tiktok.com/open_api/v1.3"
	maxResponseSize = 16 << 20
	maxRetries      = 3
	maxAdvertisers  = 100
)

var (
	// An endpoint is plain lower-case segments such as campaign/get.
	endpointPattern   = regexp.MustCompile(`^[a-z0-9_]+(/[a-z0-9_]+)*$`)
	advertiserPattern = regexp.MustCompile(`^[0-9]{5,25}$`)
)

// Client sends authenticated, read-only GET requests to the TikTok Business API.
type Client struct {
	httpClient  *http.Client
	baseURL     string
	token       string
	advertisers []string
	backoff     time.Duration
}

// Configured reports whether TIKTOK_ACCESS_TOKEN is set, without reading its value.
func Configured() bool { return strings.TrimSpace(os.Getenv("TIKTOK_ACCESS_TOKEN")) != "" }

// NewClientFromEnv reads TIKTOK_ACCESS_TOKEN (required) and TIKTOK_ADVERTISER_IDS
// (optional comma-separated allow-list). When the allow-list is set, every call is
// restricted to those advertiser accounts and list_advertisers uses it, which means
// the app secret is never needed. Credentials are never accepted as flags, because
// flags show up in the process list.
func NewClientFromEnv() (*Client, error) {
	token := strings.TrimSpace(os.Getenv("TIKTOK_ACCESS_TOKEN"))
	if token == "" {
		return nil, errors.New("set TIKTOK_ACCESS_TOKEN to a TikTok Business API access token with reporting and read permissions")
	}
	ids, err := ParseAdvertiserIDs(os.Getenv("TIKTOK_ADVERTISER_IDS"))
	if err != nil {
		return nil, fmt.Errorf("TIKTOK_ADVERTISER_IDS: %w", err)
	}
	return NewClientWithHTTPClient(&http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		apiBase, token, ids), nil
}

// ParseAdvertiserIDs parses a comma-separated list of numeric advertiser IDs.
func ParseAdvertiserIDs(value string) ([]string, error) {
	var ids []string
	seen := map[string]bool{}
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !advertiserPattern.MatchString(item) {
			return nil, fmt.Errorf("%q is not a numeric advertiser ID", item)
		}
		if !seen[item] {
			seen[item] = true
			ids = append(ids, item)
		}
	}
	if len(ids) > maxAdvertisers {
		return nil, fmt.Errorf("at most %d advertiser IDs are supported", maxAdvertisers)
	}
	return ids, nil
}

// NewClientWithHTTPClient supports deterministic tests and custom transports.
func NewClientWithHTTPClient(httpClient *http.Client, baseURL, token string, advertisers []string) *Client {
	return &Client{httpClient: httpClient, baseURL: strings.TrimRight(baseURL, "/"), token: token, advertisers: advertisers, backoff: time.Second}
}

// Advertisers returns the configured advertiser allow-list (empty means unrestricted).
func (c *Client) Advertisers() []string { return append([]string(nil), c.advertisers...) }

// Error codes in the TikTok response envelope. TikTok answers HTTP 200 even when
// a call failed, so the code field, not the HTTP status, decides the outcome.
const (
	codeSystemError   = 40001
	codeInvalidParams = 40002
	codeAuth          = 40100
	codePermission    = 40101
	codeRateLimit     = 40301
	codeNotFound      = 40400
)

// APIError is an error returned by the TikTok API, either through the HTTP
// status or through a non-zero code in an HTTP 200 body.
type APIError struct {
	Status    int
	Code      int
	Message   string
	RequestID string
}

func (e *APIError) Error() string {
	text := fmt.Sprintf("TikTok API error (HTTP %d, code %d): %s", e.Status, e.Code, e.Message)
	switch {
	case e.Code == codeAuth || e.Status == http.StatusUnauthorized:
		text += ". The access token is invalid, expired, or was revoked: create a new one and update TIKTOK_ACCESS_TOKEN"
	case e.Code == codePermission || e.Status == http.StatusForbidden:
		text += ". The token lacks a required permission or access to this advertiser account"
	case retryable(e.Status, e.Code):
		text += ". TikTok is rate limiting or unavailable; wait and retry"
	}
	if e.RequestID != "" {
		text += " [request_id " + e.RequestID + "]"
	}
	return text
}

func retryable(status, code int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return code == codeSystemError || code == codeRateLimit
}

// Response is the successful payload of one call.
type Response struct {
	Data      json.RawMessage `json:"data"`
	RequestID string          `json:"request_id"`
}

// Get performs one validated GET against endpoint (for example "campaign/get")
// and returns the data payload. The token travels only in the Access-Token header.
func (c *Client) Get(ctx context.Context, endpoint string, params url.Values) (*Response, error) {
	if !endpointPattern.MatchString(endpoint) {
		return nil, fmt.Errorf("invalid TikTok API endpoint %q", endpoint)
	}
	target := c.baseURL + "/" + endpoint + "/"
	if len(params) > 0 {
		target += "?" + params.Encode()
	}

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		response, _, retryAfter, err := c.once(ctx, target)
		if err == nil {
			return response, nil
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

func (c *Client) once(ctx context.Context, target string) (*Response, int, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, 0, 0, errors.New(c.redact(err.Error()))
	}
	req.Header.Set("Access-Token", c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, 0, ctx.Err()
		}
		return nil, 0, 0, errors.New(c.redact(err.Error()))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, resp.StatusCode, 0, errors.New(c.redact(err.Error()))
	}
	if len(body) > maxResponseSize {
		return nil, resp.StatusCode, 0, fmt.Errorf("TikTok API response is larger than %d MB; request fewer metrics, a shorter date range, or a smaller page_size", maxResponseSize>>20)
	}
	var retryAfter time.Duration
	if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
		retryAfter = time.Duration(seconds) * time.Second
	}

	var envelope struct {
		Code      json.Number     `json:"code"`
		Message   string          `json:"message"`
		RequestID string          `json:"request_id"`
		Data      json.RawMessage `json:"data"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	decodeErr := decoder.Decode(&envelope)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := &APIError{Status: resp.StatusCode, Message: c.redact(strings.TrimSpace(envelope.Message)), RequestID: envelope.RequestID}
		if decodeErr != nil || apiErr.Message == "" {
			text := strings.TrimSpace(string(body))
			if len(text) > 300 {
				text = text[:300] + "…"
			}
			apiErr.Message = c.redact(text)
		}
		if code, err := envelope.Code.Int64(); err == nil {
			apiErr.Code = int(code)
		}
		return nil, resp.StatusCode, retryAfter, apiErr
	}
	if decodeErr != nil {
		return nil, resp.StatusCode, 0, fmt.Errorf("decode TikTok API response: %w", decodeErr)
	}
	code, err := envelope.Code.Int64()
	if err != nil {
		return nil, resp.StatusCode, 0, errors.New("TikTok API response has no numeric code field")
	}
	if code != 0 {
		return nil, resp.StatusCode, retryAfter, &APIError{Status: resp.StatusCode, Code: int(code), Message: c.redact(envelope.Message), RequestID: envelope.RequestID}
	}
	data, err := c.sanitize(envelope.Data)
	if err != nil {
		return nil, resp.StatusCode, 0, err
	}
	return &Response{Data: data, RequestID: envelope.RequestID}, resp.StatusCode, 0, nil
}

func (c *Client) redact(text string) string {
	if c.token != "" {
		text = strings.ReplaceAll(text, c.token, "***REDACTED***")
	}
	return text
}

// sanitize masks the token if it appears anywhere in the data. Numbers are kept as
// exact text, so 64-bit TikTok IDs are never rounded.
func (c *Client) sanitize(data json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return json.RawMessage("null"), nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("decode TikTok API data: %w", err)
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
