// Package evumarketing provides marketing platform agents and clients.
package evumarketing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const apiVersion = "v26"

var customerIDPattern = regexp.MustCompile(`^[0-9]{10}$`)

type Client struct {
	httpClient      *http.Client
	baseURL         string
	loginCustomerID string
	developerToken  string
}

// NewClient uses the same OAuth web client credentials as the Node.js app.
// oauth2's token source refreshes and caches short-lived access tokens.
func NewClient(ctx context.Context, clientID, clientSecret, refreshToken, loginCustomerID string) *Client {
	cfg := &oauth2.Config{
		ClientID: clientID, ClientSecret: clientSecret, Endpoint: google.Endpoint,
		Scopes: []string{"https://www.googleapis.com/auth/adwords"},
	}
	return &Client{httpClient: cfg.Client(ctx, &oauth2.Token{RefreshToken: refreshToken}),
		baseURL:         "https://googleads.googleapis.com/" + apiVersion,
		loginCustomerID: normalizeCustomerID(loginCustomerID),
		developerToken:  developerToken()}
}

// developerToken identifies this application to Google Ads, separately from the
// user's sign-in. It is sent when GOOGLE_ADS_DEVELOPER_TOKEN is set.
func developerToken() string { return strings.TrimSpace(os.Getenv("GOOGLE_ADS_DEVELOPER_TOKEN")) }

// NewClientWithAccessToken uses a short-lived access token that a trusted
// backend obtained for one user. The server's own account is not involved.
func NewClientWithAccessToken(ctx context.Context, accessToken string) *Client {
	source := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: accessToken})
	return &Client{httpClient: oauth2.NewClient(ctx, source),
		baseURL:        "https://googleads.googleapis.com/" + apiVersion,
		developerToken: developerToken()}
}

// NewClientFromEnv reads OAuth secrets from GOOGLE_ADS_CLIENT_ID,
// GOOGLE_ADS_CLIENT_SECRET, GOOGLE_ADS_REFRESH_TOKEN, and the optional
// GOOGLE_ADS_LOGIN_CUSTOMER_ID.
func NewClientFromEnv(ctx context.Context) (*Client, error) {
	clientID := strings.TrimSpace(os.Getenv("GOOGLE_ADS_CLIENT_ID"))
	clientSecret := strings.TrimSpace(os.Getenv("GOOGLE_ADS_CLIENT_SECRET"))
	refreshToken := strings.TrimSpace(os.Getenv("GOOGLE_ADS_REFRESH_TOKEN"))
	if clientID == "" || clientSecret == "" || refreshToken == "" {
		return nil, fmt.Errorf("set GOOGLE_ADS_CLIENT_ID, GOOGLE_ADS_CLIENT_SECRET, and GOOGLE_ADS_REFRESH_TOKEN")
	}
	return NewClient(ctx, clientID, clientSecret, refreshToken, os.Getenv("GOOGLE_ADS_LOGIN_CUSTOMER_ID")), nil
}

// NewClientWithHTTPClient supports deterministic tests and custom transports.
func NewClientWithHTTPClient(httpClient *http.Client, baseURL, loginCustomerID string) *Client {
	return &Client{httpClient: httpClient, baseURL: strings.TrimRight(baseURL, "/"), loginCustomerID: normalizeCustomerID(loginCustomerID)}
}

func normalizeCustomerID(id string) string { return strings.ReplaceAll(strings.TrimSpace(id), "-", "") }

func (c *Client) doJSON(ctx context.Context, method, url string, payload any, out any) error {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.developerToken != "" {
		req.Header.Set("developer-token", c.developerToken)
	}
	if c.loginCustomerID != "" {
		req.Header.Set("login-customer-id", c.loginCustomerID)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Google Ads API error (%d): %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode Google Ads response: %w", err)
		}
	}
	return nil
}

type AccessibleCustomers struct {
	ResourceNames []string `json:"resourceNames"`
}

func (c *Client) ListAccessibleCustomers(ctx context.Context) (AccessibleCustomers, error) {
	var result AccessibleCustomers
	err := c.doJSON(ctx, http.MethodGet, c.baseURL+"/customers:listAccessibleCustomers", nil, &result)
	return result, err
}

func (c *Client) RunGAQL(ctx context.Context, customerID, gaql string) (json.RawMessage, error) {
	id := normalizeCustomerID(customerID)
	if !customerIDPattern.MatchString(id) {
		return nil, fmt.Errorf("customer ID must contain 10 digits")
	}
	if strings.TrimSpace(gaql) == "" {
		return nil, fmt.Errorf("GAQL query is required")
	}
	var result json.RawMessage
	err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("%s/customers/%s/googleAds:searchStream", c.baseURL, id), map[string]string{"query": gaql}, &result)
	return result, err
}

// AssetMutationPlan carries the validated operations to the explicit apply step.
type AssetMutationPlan struct {
	customerID string
	operations []any
	validation json.RawMessage
}

func (p AssetMutationPlan) Validation() json.RawMessage {
	return append(json.RawMessage(nil), p.validation...)
}

// ValidateAssets always sends validateOnly=true and returns a plan for review.
func (c *Client) ValidateAssets(ctx context.Context, customerID string, operations []any) (AssetMutationPlan, error) {
	id := normalizeCustomerID(customerID)
	if !customerIDPattern.MatchString(id) {
		return AssetMutationPlan{}, fmt.Errorf("customer ID must contain 10 digits")
	}
	if len(operations) == 0 {
		return AssetMutationPlan{}, fmt.Errorf("at least one asset operation is required")
	}
	var result json.RawMessage
	err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("%s/customers/%s/assets:mutate", c.baseURL, id), map[string]any{"operations": operations, "validateOnly": true}, &result)
	if err != nil {
		return AssetMutationPlan{}, err
	}
	return AssetMutationPlan{customerID: id, operations: operations, validation: result}, nil
}

// ApplyValidatedAssets only mutates a validated plan after explicit approval.
func (c *Client) ApplyValidatedAssets(ctx context.Context, plan AssetMutationPlan, approved bool) (json.RawMessage, error) {
	if !approved {
		return nil, fmt.Errorf("asset mutation requires explicit user approval")
	}
	if !customerIDPattern.MatchString(plan.customerID) || len(plan.operations) == 0 || len(plan.validation) == 0 {
		return nil, fmt.Errorf("asset mutation plan has not been validated")
	}
	var result json.RawMessage
	err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("%s/customers/%s/assets:mutate", c.baseURL, plan.customerID), map[string]any{"operations": plan.operations, "validateOnly": false}, &result)
	return result, err
}
