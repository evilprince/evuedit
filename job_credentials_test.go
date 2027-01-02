package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"evuedit/internal/evuanalytics"
	"evuedit/internal/evumarketing"
	"evuedit/internal/evumeta"
)

func TestParseJobCredentials(t *testing.T) {
	got, err := parseJobCredentials([]byte(`{"googleAds":{"accessToken":"ya29.user-token-value","customerId":"111-111-1111"}}`))
	if err != nil || got.GoogleAds.CustomerID != "1111111111" {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range []string{`{}`, `not json`, `{"googleAds":{"accessToken":"secret value with spaces","customerId":"1111111111"}}`, `{"googleAds":{"accessToken":"ya29.user-token-value","customerId":"12"}}`} {
		_, err := parseJobCredentials([]byte(bad))
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("%s: %v", bad, err)
		}
	}
}

// A job with a user's account reads that account, never the server's.
func TestMarketingUsesTheUsersAccount(t *testing.T) {
	var path string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = w.Write([]byte(`[{"results":[{"campaign":{"name":"Mine"}}]}]`))
	}))
	defer mock.Close()
	original := newUserGoogleAdsClient
	var usedToken string
	newUserGoogleAdsClient = func(_ context.Context, token string) *evumarketing.Client {
		usedToken = token
		return evumarketing.NewClientWithHTTPClient(mock.Client(), mock.URL, "")
	}
	defer func() { newUserGoogleAdsClient = original }()
	t.Setenv("GOOGLE_ADS_CUSTOMER_ID", "9999999999")

	ctx := context.WithValue(context.Background(), serverJobExecutionKey{}, true)
	ctx = context.WithValue(ctx, googleAdsCredentialsKey{}, &googleAdsCredentials{AccessToken: "ya29.user-token-value", CustomerID: "1111111111"})
	var out bytes.Buffer
	args := []string{"--platform", "google", "--action", "query_ads_metrics", "--customer-id", "9999999999", "--gaql", "SELECT campaign.name FROM campaign"}
	if err := (marketingTool{}).RunContext(ctx, args, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if usedToken != "ya29.user-token-value" || !strings.Contains(path, "/customers/1111111111/") {
		t.Fatalf("token used = %t, path = %s", usedToken != "", path)
	}
	if !strings.Contains(out.String(), "Mine") || strings.Contains(out.String(), "ya29") {
		t.Fatalf("output = %s", out.String())
	}
	upload := []string{"--platform", "google", "--action", "create_asset_or_mutate", "--customer-id", "1111111111", "--operations", "[]"}
	if err := (marketingTool{}).RunContext(ctx, upload, io.Discard, io.Discard); err == nil {
		t.Fatal("a user's account must be read-only")
	}
}

// Through the server: the credentials reach the job, are never written to disk,
// and are refused for other modules.
func TestServerJobCredentials(t *testing.T) {
	const token = "ya29.user-token-value"
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"results":[{"campaign":{"name":"Mine"}}]}]`))
	}))
	defer mock.Close()
	original := newUserGoogleAdsClient
	newUserGoogleAdsClient = func(context.Context, string) *evumarketing.Client {
		return evumarketing.NewClientWithHTTPClient(mock.Client(), mock.URL, "")
	}
	defer func() { newUserGoogleAdsClient = original }()

	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "jobs"), 0700); err != nil {
		t.Fatal(err)
	}
	service := newJobService(serverOptions{token: "test-token", dataDir: dataDir, maxBytes: 1 << 20})
	service.start()
	t.Cleanup(service.cancelAll)
	server := newInferenceTestServer(t, service)
	submit := func(module string) *http.Response {
		body := &bytes.Buffer{}
		writer := newMultipart(body)
		_ = writer.WriteField("module", module)
		_ = writer.WriteField("options", `{"platform":"google","action":"query_ads_metrics","customer_id":"","gaql":"SELECT campaign.name FROM campaign"}`)
		_ = writer.WriteField("credentials", `{"googleAds":{"accessToken":"`+token+`","customerId":"1111111111"}}`)
		_ = writer.Close()
		request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/jobs", body)
		request.Header.Set("Authorization", "Bearer test-token")
		request.Header.Set("Content-Type", writer.FormDataContentType())
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	refused := submit("evumeta")
	refused.Body.Close()
	if refused.StatusCode != http.StatusBadRequest {
		t.Fatalf("other module status = %d", refused.StatusCode)
	}
	response := submit("evumarketing")
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		data, _ := io.ReadAll(response.Body)
		t.Fatalf("status=%d %s", response.StatusCode, data)
	}
	var snapshot jobView
	if err := json.NewDecoder(response.Body).Decode(&snapshot); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		view := service.getJob(snapshot.ID).snapshot()
		if view.State == "failed" || time.Now().After(deadline) {
			t.Fatalf("job %s: %s", view.State, view.Error)
		}
		if view.State == "succeeded" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, root := range []string{dataDir, service.outputDir} {
		_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				if data, _ := os.ReadFile(path); strings.Contains(string(data), token) {
					t.Errorf("token written to %s", path)
				}
			}
			return nil
		})
	}
}

// An Analytics job reads the user's property, never the server's default.
func TestAnalyticsUsesTheUsersAccount(t *testing.T) {
	var path string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = w.Write([]byte(`{"metricHeaders":[{"name":"activeUsers"}],"rows":[{"metricValues":[{"value":"7"}]}]}`))
	}))
	defer mock.Close()
	original := newUserAnalyticsClient
	newUserAnalyticsClient = func(string) *evuanalytics.Client {
		return evuanalytics.NewClientWithHTTPClient(mock.Client(), mock.URL, mock.URL)
	}
	defer func() { newUserAnalyticsClient = original }()
	t.Setenv("GOOGLE_ANALYTICS_PROPERTY_ID", "999999")

	credentials, err := parseJobCredentials([]byte(`{"googleAnalytics":{"accessToken":"ya29.user-token-value","propertyId":"123456"}}`))
	if err != nil || credentials.module() != "evuanalytics" {
		t.Fatalf("%v", err)
	}
	var out bytes.Buffer
	ctx := credentials.attach(context.Background())
	if err := (analyticsTool{}).RunContext(ctx, []string{"--action", "run_report", "--property-id", "999999", "--metrics", "activeUsers"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if path != "/properties/123456:runReport" || strings.Contains(out.String(), "ya29") {
		t.Fatalf("path = %s out = %s", path, out.String())
	}
	if _, err := parseJobCredentials([]byte(`{"googleAds":{},"googleAnalytics":{}}`)); err == nil {
		t.Fatal("two accounts in one job must be refused")
	}
}

// A Meta job reads the user's account with the user's token, never the server's.
func TestMetaUsesTheUsersAccount(t *testing.T) {
	var path, token, proof string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, token, proof = r.URL.Path, r.URL.Query().Get("access_token"), r.URL.Query().Get("appsecret_proof")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer mock.Close()
	original := newUserMetaClient
	newUserMetaClient = func(token string) *evumeta.Client {
		return evumeta.NewClientWithHTTPClient(mock.Client(), mock.URL, token, "")
	}
	defer func() { newUserMetaClient = original }()
	t.Setenv("META_ACCESS_TOKEN", "server-token")
	t.Setenv("META_APP_SECRET", "server-secret")
	t.Setenv("META_AD_ACCOUNT_ID", "999999")

	credentials, err := parseJobCredentials([]byte(`{"metaAds":{"accessToken":"EAAuserTokenValue","accountId":"act_123456"}}`))
	if err != nil || credentials.module() != "evumeta" {
		t.Fatalf("%v", err)
	}
	var out bytes.Buffer
	ctx := credentials.attach(context.Background())
	if err := (metaTool{}).RunContext(ctx, []string{"--action", "get_insights"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if path != "/act_123456/insights" || token != "EAAuserTokenValue" || proof != "" || strings.Contains(out.String(), "EAAuser") {
		t.Fatalf("path = %s proof = %q out = %s", path, proof, out.String())
	}
	if _, err := parseJobCredentials([]byte(`{"metaAds":{},"googleAds":{}}`)); err == nil {
		t.Fatal("two accounts in one job must be refused")
	}
}
