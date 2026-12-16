package evulinkedin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "AQV-test-access-token-123"

func newTestClient(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := NewClientWithHTTPClient(server.Client(), server.URL, testToken, DefaultAPIVersion)
	client.backoff = time.Millisecond
	return client, server
}

func TestGetSendsHeadersAndFinderHeader(t *testing.T) {
	var gotAuth, gotVersion, gotProtocol, gotFinder, gotQuery, gotPath string
	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s", r.Method)
		}
		gotAuth, gotVersion, gotProtocol = r.Header.Get("Authorization"), r.Header.Get("Linkedin-Version"), r.Header.Get("X-Restli-Protocol-Version")
		gotFinder, gotQuery, gotPath = r.Header.Get("X-RestLi-Method"), r.URL.RawQuery, r.URL.EscapedPath()
		_, _ = w.Write([]byte(`{"elements":[]}`))
	})
	if _, err := client.Get(context.Background(), "rest/adAccounts/12345/creatives/urn%3Ali%3AsponsoredCreative%3A99", "q=criteria&pageSize=5", true); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer "+testToken || gotVersion != DefaultAPIVersion || gotProtocol != "2.0.0" || gotFinder != "FINDER" {
		t.Fatalf("headers: %q %q %q %q", gotAuth, gotVersion, gotProtocol, gotFinder)
	}
	if gotQuery != "q=criteria&pageSize=5" || gotPath != "/rest/adAccounts/12345/creatives/urn%3Ali%3AsponsoredCreative%3A99" {
		t.Fatalf("request = %s ? %s", gotPath, gotQuery)
	}
	if _, err := client.Get(context.Background(), "rest/adAccounts", "q=search", false); err != nil || gotFinder != "" {
		t.Fatalf("finder header on a plain request: %q, %v", gotFinder, err)
	}
}

func TestGetRedactsTokenFromResultsAndErrors(t *testing.T) {
	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/leak" {
			http.Error(w, `{"message":"bad token `+testToken+`","status":400}`, http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"elements":[{"name":"x ` + testToken + `"}],"paging":{"links":[]}}`))
	})
	data, err := client.Get(context.Background(), "rest/adAccounts", "q=search", false)
	if err != nil || strings.Contains(string(data), testToken) || !strings.Contains(string(data), "REDACTED") {
		t.Fatalf("result not redacted: %s %v", data, err)
	}
	_, err = client.Get(context.Background(), "rest/leak", "", false)
	if err == nil || strings.Contains(err.Error(), testToken) {
		t.Fatalf("error leaked token: %v", err)
	}
}

func TestGetRetriesTransientAndNotClientErrors(t *testing.T) {
	var calls int32
	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) < 3 {
			http.Error(w, `{"message":"slow down","status":429}`, http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	if _, err := client.Get(context.Background(), "rest/adAccounts", "", false); err != nil || calls != 3 {
		t.Fatalf("calls = %d, err = %v", calls, err)
	}

	calls = 0
	client, _ = newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		http.Error(w, `{"message":"bad query","status":400,"code":"INVALID"}`, http.StatusBadRequest)
	})
	if _, err := client.Get(context.Background(), "rest/adAccounts", "", false); err == nil || calls != 1 {
		t.Fatalf("a 400 was retried: calls = %d, err = %v", calls, err)
	}

	calls = 0
	client, _ = newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		http.Error(w, `{"message":"down","status":503}`, http.StatusServiceUnavailable)
	})
	if _, err := client.Get(context.Background(), "rest/adAccounts", "", false); err == nil || calls != maxRetries+1 {
		t.Fatalf("calls = %d, err = %v", calls, err)
	}
}

func TestGetMapsAuthErrorsToHints(t *testing.T) {
	for status, want := range map[int]string{401: "LINKEDIN_ACCESS_TOKEN", 403: "r_ads", 426: "LINKEDIN_API_VERSION"} {
		client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"message":"nope","status":0}`, status)
		})
		_, err := client.Get(context.Background(), "rest/adAccounts", "", false)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("status %d: error = %v, want mention of %s", status, err, want)
		}
	}
}

func TestRefreshOn401IsInMemoryAndHappensOnce(t *testing.T) {
	const newToken = "AQV-fresh-token-456"
	const refreshToken = "AQV-refresh-789"
	var refreshes, tokenCalls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&refreshes, 1)
		_ = r.ParseForm()
		if r.Method != http.MethodPost || r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != refreshToken ||
			r.Form.Get("client_id") != "cid" || r.Form.Get("client_secret") != "csecret" {
			http.Error(w, `{"error":"invalid_request"}`, http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"` + newToken + `","expires_in":5184000}`))
	})
	mux.HandleFunc("/rest/adAccounts", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&tokenCalls, 1)
		if r.Header.Get("Authorization") != "Bearer "+newToken {
			http.Error(w, `{"message":"expired","status":401}`, http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"elements":[]}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	client := NewClientWithHTTPClient(server.Client(), server.URL, testToken, DefaultAPIVersion)
	client.backoff = time.Millisecond
	client.EnableRefresh(server.URL+"/oauth", "cid", "csecret", refreshToken)
	if _, err := client.Get(context.Background(), "rest/adAccounts", "", false); err != nil {
		t.Fatal(err)
	}
	if refreshes != 1 || tokenCalls != 2 {
		t.Fatalf("refreshes = %d, api calls = %d", refreshes, tokenCalls)
	}
	// The new token is used from now on without refreshing again.
	if _, err := client.Get(context.Background(), "rest/adAccounts", "", false); err != nil || refreshes != 1 {
		t.Fatalf("second call: refreshes = %d, err = %v", refreshes, err)
	}
}

func TestFailedRefreshReportsTheAuthError(t *testing.T) {
	var apiCalls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
	})
	mux.HandleFunc("/rest/adAccounts", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&apiCalls, 1)
		http.Error(w, `{"message":"expired","status":401}`, http.StatusUnauthorized)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	client := NewClientWithHTTPClient(server.Client(), server.URL, testToken, DefaultAPIVersion)
	client.EnableRefresh(server.URL+"/oauth", "cid", "csecret", "r")
	_, err := client.Get(context.Background(), "rest/adAccounts", "", false)
	if err == nil || !strings.Contains(err.Error(), "LINKEDIN_ACCESS_TOKEN") || apiCalls != 1 {
		t.Fatalf("err = %v, api calls = %d", err, apiCalls)
	}
}

func TestGetRefusesUnsafePathsAndQueriesWithoutARequest(t *testing.T) {
	var calls int32
	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&calls, 1) })
	for _, path := range []string{"", "rest", "../etc/passwd", "rest/../x", "rest/adAccounts/1?x=1", "v2/me", "rest/adAccounts//1", "rest/adAccounts/%2e%2e", "http://evil.test/rest/x"} {
		if _, err := client.Get(context.Background(), path, "", false); err == nil {
			t.Errorf("path %q accepted", path)
		}
	}
	for _, query := range []string{"q=search#x", "q=a b", "q=a/b", "q=a?b", "q=\"x\""} {
		if _, err := client.Get(context.Background(), "rest/adAccounts", query, false); err == nil {
			t.Errorf("query %q accepted", query)
		}
	}
	if calls != 0 {
		t.Fatalf("%d requests were sent", calls)
	}
}

func TestNewClientFromEnv(t *testing.T) {
	t.Setenv("LINKEDIN_ACCESS_TOKEN", "")
	if Configured() {
		t.Fatal("Configured() true without a token")
	}
	if _, err := NewClientFromEnv(); err == nil || !strings.Contains(err.Error(), "LINKEDIN_ACCESS_TOKEN") {
		t.Fatalf("error = %v", err)
	}
	t.Setenv("LINKEDIN_ACCESS_TOKEN", testToken)
	t.Setenv("LINKEDIN_API_VERSION", "latest")
	if _, err := NewClientFromEnv(); err == nil || !strings.Contains(err.Error(), "LINKEDIN_API_VERSION") {
		t.Fatalf("bad version accepted: %v", err)
	}
	t.Setenv("LINKEDIN_API_VERSION", "202612")
	client, err := NewClientFromEnv()
	if err != nil || client.version != "202612" || !Configured() {
		t.Fatalf("client = %+v, err = %v", client, err)
	}
	t.Setenv("LINKEDIN_API_VERSION", "")
	client, err = NewClientFromEnv()
	if err != nil || client.version != DefaultAPIVersion || client.tokenURL != "" {
		t.Fatalf("default client = %+v, err = %v", client, err)
	}
	t.Setenv("LINKEDIN_CLIENT_ID", "id")
	t.Setenv("LINKEDIN_CLIENT_SECRET", "secret")
	t.Setenv("LINKEDIN_REFRESH_TOKEN", "refresh")
	client, _ = NewClientFromEnv()
	if client.tokenURL == "" {
		t.Fatal("refresh was not enabled with all three variables set")
	}
}
