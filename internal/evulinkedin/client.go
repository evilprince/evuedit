// Package evulinkedin is a read-only client and agent for the LinkedIn Marketing
// API. It never creates, changes, or deletes anything.
package evulinkedin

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
	"sync"
	"time"
)

// DefaultAPIVersion is the Linkedin-Version header value used unless
// LINKEDIN_API_VERSION says otherwise. LinkedIn sunsets each version about a year
// after release, so this is easy to override without a rebuild.
const DefaultAPIVersion = "202611"

const (
	apiHost         = "https://api.linkedin.com"
	tokenEndpoint   = "https://www.linkedin.com/oauth/v2/accessToken"
	maxResponseSize = 16 << 20
	maxRetries      = 3
)

var (
	versionPattern = regexp.MustCompile(`^20[0-9]{2}(0[1-9]|1[0-2])$`)
	// A request path is /rest/ followed by plain segments, or a URL-encoded URN
	// segment such as urn%3Ali%3AsponsoredCreative%3A123.
	pathPattern = regexp.MustCompile(`^rest/(?:[A-Za-z0-9]+|urn%3Ali%3A[A-Za-z]+%3A[0-9]+)(?:/(?:[A-Za-z0-9]+|urn%3Ali%3A[A-Za-z]+%3A[0-9]+))*$`)
	// A query is built only from validated tokens; this is the last line of defence.
	queryPattern = regexp.MustCompile(`^[A-Za-z0-9_.=&%(),:\-]*$`)
)

// Client sends authenticated, read-only GET requests to the LinkedIn API.
type Client struct {
	httpClient *http.Client
	baseURL    string
	version    string
	backoff    time.Duration

	mu           sync.Mutex
	token        string
	refreshToken string
	clientID     string
	clientSecret string
	tokenURL     string
}

// Configured reports whether LINKEDIN_ACCESS_TOKEN is set, without reading its value.
func Configured() bool { return strings.TrimSpace(os.Getenv("LINKEDIN_ACCESS_TOKEN")) != "" }

// NewClientFromEnv reads LINKEDIN_ACCESS_TOKEN (required) and LINKEDIN_API_VERSION
// (optional). If LINKEDIN_CLIENT_ID, LINKEDIN_CLIENT_SECRET and LINKEDIN_REFRESH_TOKEN
// are all set, an expired access token is refreshed in memory (nothing is written
// to disk). Credentials are never accepted as flags, because flags show up in the
// process list.
func NewClientFromEnv() (*Client, error) {
	token := strings.TrimSpace(os.Getenv("LINKEDIN_ACCESS_TOKEN"))
	if token == "" {
		return nil, errors.New("set LINKEDIN_ACCESS_TOKEN to a LinkedIn access token with the r_ads and r_ads_reporting scopes")
	}
	version := strings.TrimSpace(os.Getenv("LINKEDIN_API_VERSION"))
	if version == "" {
		version = DefaultAPIVersion
	}
	if !versionPattern.MatchString(version) {
		return nil, fmt.Errorf("LINKEDIN_API_VERSION %q is not a LinkedIn API version such as %s", version, DefaultAPIVersion)
	}
	c := NewClientWithHTTPClient(&http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		apiHost, token, version)
	id := strings.TrimSpace(os.Getenv("LINKEDIN_CLIENT_ID"))
	secret := strings.TrimSpace(os.Getenv("LINKEDIN_CLIENT_SECRET"))
	refresh := strings.TrimSpace(os.Getenv("LINKEDIN_REFRESH_TOKEN"))
	if id != "" && secret != "" && refresh != "" {
		c.EnableRefresh(tokenEndpoint, id, secret, refresh)
	}
	return c, nil
}

// NewClientWithHTTPClient supports deterministic tests and custom transports.
func NewClientWithHTTPClient(httpClient *http.Client, baseURL, token, version string) *Client {
	return &Client{httpClient: httpClient, baseURL: strings.TrimRight(baseURL, "/"), token: token, version: version, backoff: time.Second}
}

// EnableRefresh lets the client exchange a refresh token for a new access token
// when LinkedIn answers 401. The new token is kept in memory only.
func (c *Client) EnableRefresh(tokenURL, clientID, clientSecret, refreshToken string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tokenURL, c.clientID, c.clientSecret, c.refreshToken = tokenURL, clientID, clientSecret, refreshToken
}

// APIError is an error response from the LinkedIn API.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	text := fmt.Sprintf("LinkedIn API error (HTTP %d", e.Status)
	if e.Code != "" {
		text += ", " + e.Code
	}
	text += "): " + e.Message
	switch {
	case e.Status == http.StatusUnauthorized:
		text += ". The access token is invalid or expired (LinkedIn tokens last about 60 days): create a new one and update LINKEDIN_ACCESS_TOKEN"
	case e.Status == http.StatusForbidden:
		text += ". The token lacks a required scope (r_ads, r_ads_reporting) or your LinkedIn user has no role on this ad account"
	case e.Status == http.StatusUpgradeRequired:
		text += ". This API version is no longer active: set LINKEDIN_API_VERSION to a current version"
	case retryable(e.Status):
		text += ". LinkedIn is rate limiting or unavailable; wait and retry"
	}
	return text
}

func retryable(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// Get performs one validated GET and returns the sanitized JSON body. rawQuery
// must already be in LinkedIn's Rest.li encoding; it is checked against a strict
// character set. finder adds the X-RestLi-Method: FINDER header some endpoints use.
func (c *Client) Get(ctx context.Context, path, rawQuery string, finder bool) (json.RawMessage, error) {
	if !pathPattern.MatchString(path) {
		return nil, fmt.Errorf("invalid LinkedIn API path %q", path)
	}
	if !queryPattern.MatchString(rawQuery) {
		return nil, errors.New("invalid LinkedIn API query")
	}
	endpoint := c.baseURL + "/" + path
	if rawQuery != "" {
		endpoint += "?" + rawQuery
	}

	refreshed := false
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		body, status, retryAfter, err := c.once(ctx, endpoint, finder)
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
			if apiErr.Status == http.StatusUnauthorized && !refreshed {
				refreshed = true
				if c.refresh(ctx) {
					attempt-- // the refresh is not a retry of a transient failure
					continue
				}
			}
			transient = retryable(apiErr.Status)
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

func (c *Client) currentToken() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token
}

func (c *Client) once(ctx context.Context, endpoint string, finder bool) ([]byte, int, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, 0, errors.New(c.redact(err.Error()))
	}
	req.Header.Set("Authorization", "Bearer "+c.currentToken())
	req.Header.Set("Linkedin-Version", c.version)
	req.Header.Set("X-Restli-Protocol-Version", "2.0.0")
	req.Header.Set("Accept", "application/json")
	if finder {
		req.Header.Set("X-RestLi-Method", "FINDER")
	}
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
		return nil, 0, 0, fmt.Errorf("LinkedIn API response is larger than %d MB; request fewer metrics or a shorter date range", maxResponseSize>>20)
	}
	var retryAfter time.Duration
	if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
		retryAfter = time.Duration(seconds) * time.Second
	}
	return data, resp.StatusCode, retryAfter, nil
}

// refresh exchanges the refresh token for a new access token, in memory only.
func (c *Client) refresh(ctx context.Context) bool {
	c.mu.Lock()
	tokenURL, id, secret, refresh := c.tokenURL, c.clientID, c.clientSecret, c.refreshToken
	c.mu.Unlock()
	if tokenURL == "" || refresh == "" {
		return false
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {id}, "client_secret": {secret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return false
	}
	var payload struct {
		AccessToken string `json:"access_token"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&payload) != nil || payload.AccessToken == "" {
		return false
	}
	c.mu.Lock()
	c.token = payload.AccessToken
	c.mu.Unlock()
	return true
}

func (c *Client) apiError(status int, body []byte) error {
	var payload struct {
		Message          string `json:"message"`
		Code             string `json:"code"`
		ServiceErrorCode int    `json:"serviceErrorCode"`
	}
	if json.Unmarshal(body, &payload) != nil || payload.Message == "" {
		text := strings.TrimSpace(string(body))
		if len(text) > 300 {
			text = text[:300] + "…"
		}
		return &APIError{Status: status, Message: c.redact(text)}
	}
	code := payload.Code
	if code == "" && payload.ServiceErrorCode != 0 {
		code = "serviceErrorCode " + strconv.Itoa(payload.ServiceErrorCode)
	}
	return &APIError{Status: status, Code: code, Message: c.redact(payload.Message)}
}

func (c *Client) redact(text string) string {
	c.mu.Lock()
	secrets := []string{c.token, c.refreshToken, c.clientSecret}
	c.mu.Unlock()
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "***REDACTED***")
		}
	}
	return text
}

// sanitize masks the credentials if they appear anywhere in the response.
func (c *Client) sanitize(body []byte) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("decode LinkedIn API response: %w", err)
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
