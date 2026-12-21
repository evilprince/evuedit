// Package evumsads is a read-only client and agent for the Microsoft Advertising
// (Bing Ads) REST API. It never creates, changes, or deletes campaigns.
//
// Only the REST interface is used: Microsoft has announced that the SOAP
// interface is scheduled for full deprecation on 31 January 2027.
package evumsads

import (
	"archive/zip"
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

const (
	maxResponseSize  = 16 << 20
	maxDownloadSize  = 32 << 20
	maxUnzippedSize  = 64 << 20
	maxRetries       = 3
	maxAccounts      = 100
	tokenEndpoint    = "https://login.microsoftonline.com/common/oauth2/v2.0/token"
	oauthScope       = "https://ads.microsoft.com/msads.manage offline_access"
	defaultPollEvery = 5 * time.Second
	maxPollEvery     = 15 * time.Second
	defaultPollTotal = 5 * time.Minute
)

// Service names select the Microsoft host. The hosts are fixed.
const (
	ServiceReporting  = "reporting"
	ServiceCampaign   = "campaign"
	ServiceClientCent = "clientcenter"
)

var (
	pathPattern    = regexp.MustCompile(`^[A-Za-z0-9]+(/[A-Za-z0-9]+)*$`)
	numericID      = regexp.MustCompile(`^[0-9]{1,20}$`)
	downloadSuffix = []string{".microsoft.com", ".windows.net", ".azureedge.net", ".bing.com"}
)

// Client sends authenticated, read-only requests to the Microsoft Advertising REST API.
type Client struct {
	httpClient     *http.Client
	hosts          map[string]string
	developerToken string
	customerID     string
	accounts       []string
	backoff        time.Duration
	pollEvery      time.Duration
	pollTotal      time.Duration
	allowDownload  func(*url.URL) bool

	mu           sync.Mutex
	token        string
	refreshToken string
	clientID     string
	clientSecret string
	tokenURL     string
}

// Configured reports whether the two required credentials are set, without reading their values.
func Configured() bool {
	return strings.TrimSpace(os.Getenv("MSADS_ACCESS_TOKEN")) != "" && strings.TrimSpace(os.Getenv("MSADS_DEVELOPER_TOKEN")) != ""
}

// NewClientFromEnv reads MSADS_DEVELOPER_TOKEN and MSADS_ACCESS_TOKEN (required),
// MSADS_CUSTOMER_ID and MSADS_ACCOUNT_IDS (optional), MSADS_SANDBOX=true for
// Microsoft's sandbox, and MSADS_CLIENT_ID + MSADS_REFRESH_TOKEN (+ MSADS_CLIENT_SECRET
// for web apps) to renew an expired access token in memory. Credentials are never
// accepted as flags, because flags show up in the process list.
func NewClientFromEnv() (*Client, error) {
	token := strings.TrimSpace(os.Getenv("MSADS_ACCESS_TOKEN"))
	developer := strings.TrimSpace(os.Getenv("MSADS_DEVELOPER_TOKEN"))
	if token == "" || developer == "" {
		return nil, errors.New("set MSADS_ACCESS_TOKEN (a Microsoft Advertising OAuth access token) and MSADS_DEVELOPER_TOKEN (your developer token)")
	}
	customer := strings.TrimSpace(os.Getenv("MSADS_CUSTOMER_ID"))
	if customer != "" && !numericID.MatchString(customer) {
		return nil, errors.New("MSADS_CUSTOMER_ID must be numeric")
	}
	ids, err := ParseAccountIDs(os.Getenv("MSADS_ACCOUNT_IDS"))
	if err != nil {
		return nil, fmt.Errorf("MSADS_ACCOUNT_IDS: %w", err)
	}
	suffix := "bingads.microsoft.com"
	if strings.EqualFold(strings.TrimSpace(os.Getenv("MSADS_SANDBOX")), "true") {
		suffix = "sandbox.bingads.microsoft.com"
	}
	hosts := map[string]string{
		ServiceReporting:  "https://reporting.api." + suffix,
		ServiceCampaign:   "https://campaign.api." + suffix,
		ServiceClientCent: "https://clientcenter.api." + suffix,
	}
	httpClient := &http.Client{Timeout: 120 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	c := newClient(httpClient, hosts, developer, token, customer, ids)
	if id, refresh := strings.TrimSpace(os.Getenv("MSADS_CLIENT_ID")), strings.TrimSpace(os.Getenv("MSADS_REFRESH_TOKEN")); id != "" && refresh != "" {
		c.EnableRefresh(tokenEndpoint, id, strings.TrimSpace(os.Getenv("MSADS_CLIENT_SECRET")), refresh)
	}
	return c, nil
}

func newClient(httpClient *http.Client, hosts map[string]string, developer, token, customer string, accounts []string) *Client {
	trimmed := map[string]string{}
	for key, value := range hosts {
		trimmed[key] = strings.TrimRight(value, "/")
	}
	return &Client{httpClient: httpClient, hosts: trimmed, developerToken: developer, token: token, customerID: customer, accounts: accounts,
		backoff: time.Second, pollEvery: defaultPollEvery, pollTotal: defaultPollTotal,
		allowDownload: func(u *url.URL) bool {
			if u.Scheme != "https" || u.User != nil {
				return false
			}
			host := strings.ToLower(u.Hostname())
			for _, suffix := range downloadSuffix {
				if strings.HasSuffix(host, suffix) {
					return true
				}
			}
			return false
		}}
}

// NewClientWithHTTPClient sends every service to one base URL, for deterministic tests.
func NewClientWithHTTPClient(httpClient *http.Client, baseURL, developer, token, customer string, accounts []string) *Client {
	c := newClient(httpClient, map[string]string{ServiceReporting: baseURL, ServiceCampaign: baseURL, ServiceClientCent: baseURL}, developer, token, customer, accounts)
	c.allowDownload = func(u *url.URL) bool { return u.User == nil && (u.Scheme == "http" || u.Scheme == "https") }
	return c
}

// EnableRefresh lets the client exchange a refresh token for a new access token
// once when Microsoft answers 401. The new token is kept in memory only.
func (c *Client) EnableRefresh(tokenURL, clientID, clientSecret, refreshToken string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tokenURL, c.clientID, c.clientSecret, c.refreshToken = tokenURL, clientID, clientSecret, refreshToken
}

// ParseAccountIDs parses a comma-separated list of numeric account IDs.
func ParseAccountIDs(value string) ([]string, error) {
	var ids []string
	seen := map[string]bool{}
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !numericID.MatchString(item) {
			return nil, fmt.Errorf("%q is not a numeric account ID", item)
		}
		if !seen[item] {
			seen[item] = true
			ids = append(ids, item)
		}
	}
	if len(ids) > maxAccounts {
		return nil, fmt.Errorf("at most %d account IDs are supported", maxAccounts)
	}
	return ids, nil
}

// Accounts returns the configured account allow-list (empty means unrestricted).
func (c *Client) Accounts() []string { return append([]string(nil), c.accounts...) }

// CustomerID returns the configured customer ID, which may be empty.
func (c *Client) CustomerID() string { return c.customerID }

// APIError is an error returned by the Microsoft Advertising API.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	text := fmt.Sprintf("Microsoft Advertising API error (HTTP %d", e.Status)
	if e.Code != "" {
		text += ", " + e.Code
	}
	text += "): " + e.Message
	switch {
	case e.Status == http.StatusUnauthorized:
		text += ". The access token is invalid or expired: create a new one and update MSADS_ACCESS_TOKEN"
	case e.Status == http.StatusForbidden:
		text += ". The user or developer token lacks access to this account or customer"
	case e.rateLimited():
		text += ". Microsoft is rate limiting this app; wait a minute and retry"
	}
	return text
}

func (e *APIError) rateLimited() bool {
	return e.Status == http.StatusTooManyRequests || e.Code == "117" || strings.Contains(e.Code, "CallRateExceeded") || strings.Contains(e.Message, "CallRateExceeded")
}

func (e *APIError) transient() bool {
	return e.rateLimited() || e.Status == http.StatusRequestTimeout || e.Status >= 500 && e.Status != http.StatusNotImplemented
}

// Post sends a JSON POST to a Microsoft service and returns the JSON response.
// accountID, when set, is sent as CustomerAccountId.
func (c *Client) Post(ctx context.Context, service, path, accountID string, body any) (json.RawMessage, error) {
	host, ok := c.hosts[service]
	if !ok || !pathPattern.MatchString(path) {
		return nil, fmt.Errorf("invalid Microsoft Advertising request %s/%s", service, path)
	}
	if accountID != "" && !numericID.MatchString(accountID) {
		return nil, errors.New("invalid account ID")
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	refreshed := false
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		data, err := c.once(ctx, host+"/"+path, service, accountID, payload)
		if err == nil {
			return data, nil
		}
		lastErr = err
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			return nil, err
		}
		if apiErr.Status == http.StatusUnauthorized && !refreshed {
			refreshed = true
			if rerr := c.refresh(ctx); rerr == nil {
				attempt--
				continue
			} else if !errors.Is(rerr, errNoRefresh) {
				return nil, fmt.Errorf("%w; refreshing the token also failed: %v", apiErr, rerr)
			}
		}
		if !apiErr.transient() || attempt == maxRetries || ctx.Err() != nil {
			break
		}
		wait := c.backoff << attempt
		if apiErr.rateLimited() && wait < 2*time.Second && c.backoff >= time.Second {
			wait = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil, lastErr
}

func (c *Client) once(ctx context.Context, target, service, accountID string, payload []byte) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		return nil, errors.New(c.redact(err.Error()))
	}
	c.mu.Lock()
	token := c.token
	c.mu.Unlock()
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("DeveloperToken", c.developerToken)
	if service != ServiceClientCent {
		if c.customerID != "" {
			req.Header.Set("CustomerId", c.customerID)
		}
		if accountID != "" {
			req.Header.Set("CustomerAccountId", accountID)
		}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New(c.redact(err.Error()))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, errors.New(c.redact(err.Error()))
	}
	if len(body) > maxResponseSize {
		return nil, fmt.Errorf("Microsoft Advertising response is larger than %d MB", maxResponseSize>>20)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		code, message := errorDetails(body)
		return nil, &APIError{Status: resp.StatusCode, Code: c.redact(code), Message: c.redact(message)}
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return json.RawMessage("{}"), nil
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("decode Microsoft Advertising response: %w", err)
	}
	encoded, err := json.Marshal(c.scrub(value))
	if err != nil {
		return nil, err
	}
	// Microsoft can answer HTTP 200 with a fault body; surface it rather than treat it as data.
	if object, ok := value.(map[string]any); ok {
		if _, hasOps := object["OperationErrors"]; hasOps && nonEmpty(object["OperationErrors"]) {
			code, message := errorDetails(body)
			return nil, &APIError{Status: resp.StatusCode, Code: c.redact(code), Message: c.redact(message)}
		}
	}
	return encoded, nil
}

func nonEmpty(value any) bool {
	list, ok := value.([]any)
	return ok && len(list) > 0
}

// errorDetails digs a code and message out of whatever JSON error shape Microsoft
// returns (OperationErrors, BatchErrors, a top-level error, or plain text), since
// the REST error body is not documented precisely.
func errorDetails(body []byte) (string, string) {
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		text := strings.TrimSpace(string(body))
		if len(text) > 300 {
			text = text[:300] + "…"
		}
		if text == "" {
			text = "no error details returned"
		}
		return "", text
	}
	var code, message string
	var walk func(any, int)
	walk = func(node any, depth int) {
		if depth > 6 || (code != "" && message != "") {
			return
		}
		switch typed := node.(type) {
		case map[string]any:
			for _, key := range []string{"ErrorCode", "errorCode", "Code", "code", "error"} {
				if text := scalarString(typed[key]); text != "" && code == "" {
					code = text
				}
			}
			for _, key := range []string{"Message", "message", "error_description", "Details", "details"} {
				if text := scalarString(typed[key]); text != "" && message == "" {
					message = text
				}
			}
			for _, key := range []string{"OperationErrors", "BatchErrors", "Errors", "errors", "error", "Fault", "detail"} {
				walk(typed[key], depth+1)
			}
		case []any:
			for _, item := range typed {
				walk(item, depth+1)
			}
		}
	}
	walk(value, 0)
	if message == "" {
		message = "request failed"
		if len(body) < 300 {
			message = strings.TrimSpace(string(body))
		}
	}
	return code, message
}

func scalarString(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	}
	return ""
}

var errNoRefresh = errors.New("token refresh is not configured")

func (c *Client) refresh(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refreshToken == "" || c.clientID == "" {
		return errNoRefresh
	}
	form := url.Values{"client_id": {c.clientID}, "grant_type": {"refresh_token"}, "refresh_token": {c.refreshToken}, "scope": {oauthScope}}
	if c.clientSecret != "" {
		form.Set("client_secret", c.clientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return errors.New("could not build the token request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return errors.New(c.redactLocked(err.Error()))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var reply struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		Error        string `json:"error"`
	}
	_ = json.Unmarshal(body, &reply)
	if resp.StatusCode != http.StatusOK || reply.AccessToken == "" {
		reason := reply.Error
		if reason == "" {
			reason = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		if reason == "invalid_grant" {
			reason += " (the refresh token expired or was revoked: sign in again to get a new one)"
		}
		return errors.New("Microsoft sign-in refused the refresh: " + reason)
	}
	c.token = reply.AccessToken
	if reply.RefreshToken != "" {
		c.refreshToken = reply.RefreshToken
	}
	return nil
}

func (c *Client) redact(text string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.redactLocked(text)
}

func (c *Client) redactLocked(text string) string {
	for _, secret := range []string{c.token, c.developerToken, c.refreshToken, c.clientSecret} {
		if len(secret) >= 8 {
			text = strings.ReplaceAll(text, secret, "***REDACTED***")
		}
	}
	return text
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
	}
	return value
}

// Download fetches a pre-signed report URL and returns the first file of its ZIP.
// The URL is checked against Microsoft host names, no credentials are sent to it,
// and both the compressed and the unpacked sizes are capped.
func (c *Client) Download(ctx context.Context, rawURL string) ([]byte, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || !c.allowDownload(parsed) {
		return nil, errors.New("refusing to download a report from an unexpected address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, errors.New("invalid report download address")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, errors.New("download report: " + hostOnly(err.Error(), parsed))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download report: HTTP %d (the link is only valid for five minutes)", resp.StatusCode)
	}
	compressed, err := io.ReadAll(io.LimitReader(resp.Body, maxDownloadSize+1))
	if err != nil {
		return nil, errors.New("download report: " + hostOnly(err.Error(), parsed))
	}
	if len(compressed) > maxDownloadSize {
		return nil, fmt.Errorf("the report is larger than %d MB; request fewer columns or a shorter date range", maxDownloadSize>>20)
	}
	archive, err := zip.NewReader(bytes.NewReader(compressed), int64(len(compressed)))
	if err != nil {
		return nil, fmt.Errorf("the downloaded report is not a ZIP file: %w", err)
	}
	for _, file := range archive.File {
		if file.FileInfo().IsDir() {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		data, err := io.ReadAll(io.LimitReader(reader, maxUnzippedSize+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxUnzippedSize {
			return nil, fmt.Errorf("the unpacked report is larger than %d MB", maxUnzippedSize>>20)
		}
		return data, nil
	}
	return nil, errors.New("the downloaded report ZIP is empty")
}

// hostOnly removes the (signed) query string of a download address from an error.
func hostOnly(text string, u *url.URL) string {
	if u.RawQuery != "" {
		text = strings.ReplaceAll(text, u.RawQuery, "…")
	}
	return text
}
