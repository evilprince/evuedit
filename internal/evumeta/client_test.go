package evumeta

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "EAAB-secret-token-value"

func newMock(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *Client) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := NewClientWithHTTPClient(server.Client(), server.URL+"/v26.0", testToken, "")
	client.backoff = time.Millisecond
	return server, client
}

func TestGetSignsRequestAndStripsPagingURLs(t *testing.T) {
	secret := "app-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET only", r.Method)
		}
		if r.URL.Path != "/v26.0/act_12345/campaigns" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("access_token") != testToken {
			t.Errorf("missing access token")
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(testToken))
		if got := r.URL.Query().Get("appsecret_proof"); got != hex.EncodeToString(mac.Sum(nil)) {
			t.Errorf("appsecret_proof = %q", got)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"1","name":"A ` + testToken + `"}],"paging":{"cursors":{"before":"b1","after":"a1"},"next":"https://graph.facebook.com/v26.0/act_12345/campaigns?access_token=` + testToken + `&after=a1","previous":"https://x?access_token=` + testToken + `"}}`))
	}))
	defer server.Close()
	client := NewClientWithHTTPClient(server.Client(), server.URL+"/v26.0", testToken, secret)
	body, err := client.Get(context.Background(), "act_12345/campaigns", url.Values{"fields": {"id,name"}})
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if strings.Contains(text, testToken) || strings.Contains(text, "access_token") {
		t.Fatalf("token leaked into the result: %s", text)
	}
	var parsed struct {
		Paging struct {
			Cursors     map[string]string `json:"cursors"`
			HasNextPage bool              `json:"hasNextPage"`
			Next        *string           `json:"next"`
		} `json:"paging"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatal(err)
	}
	if !parsed.Paging.HasNextPage || parsed.Paging.Next != nil || parsed.Paging.Cursors["after"] != "a1" {
		t.Fatalf("paging not sanitized correctly: %s", text)
	}
}

func TestRetriesRateLimitThenSucceeds(t *testing.T) {
	var calls int32
	_, client := newMock(t, func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) < 3 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Application request limit reached","type":"OAuthException","code":4}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	if _, err := client.Get(context.Background(), "me", nil); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
}

func TestDoesNotRetryClientErrorsAndMapsExpiredToken(t *testing.T) {
	var calls int32
	_, client := newMock(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"Error validating access token: ` + testToken + ` expired","type":"OAuthException","code":190,"fbtrace_id":"TRACE1"}}`))
	})
	_, err := client.Get(context.Background(), "me", nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if calls != 1 {
		t.Fatalf("a non-transient error was retried %d times", calls)
	}
	text := err.Error()
	if strings.Contains(text, testToken) {
		t.Fatalf("token leaked into the error: %s", text)
	}
	for _, want := range []string{"code 190", "expired", "META_ACCESS_TOKEN", "TRACE1"} {
		if !strings.Contains(text, want) {
			t.Fatalf("error %q missing %q", text, want)
		}
	}
}

func TestGivesUpAfterRetriesAndRedactsTransportErrors(t *testing.T) {
	var calls int32
	server, client := newMock(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	if _, err := client.Get(context.Background(), "me", nil); err == nil {
		t.Fatal("expected an error")
	}
	if calls != maxRetries+1 {
		t.Fatalf("calls = %d, want %d", calls, maxRetries+1)
	}
	server.Close()
	_, err := client.Get(context.Background(), "me", nil)
	if err == nil || strings.Contains(err.Error(), testToken) {
		t.Fatalf("transport error must not contain the token: %v", err)
	}
}

func TestRejectsUnsafePathsWithoutRequests(t *testing.T) {
	var calls int32
	_, client := newMock(t, func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&calls, 1) })
	for _, path := range []string{"", "../me", "me?x=1", "me/../x", "a b", "https://evil.example/x"} {
		if _, err := client.Get(context.Background(), path, nil); err == nil {
			t.Errorf("path %q accepted", path)
		}
	}
	if calls != 0 {
		t.Fatalf("%d requests were made for invalid paths", calls)
	}
}

func TestClientFromEnv(t *testing.T) {
	t.Setenv("META_ACCESS_TOKEN", "")
	if Configured() {
		t.Fatal("Configured() true without a token")
	}
	if _, err := NewClientFromEnv(); err == nil || !strings.Contains(err.Error(), "META_ACCESS_TOKEN") {
		t.Fatalf("missing token error = %v", err)
	}
	t.Setenv("META_ACCESS_TOKEN", "token")
	t.Setenv("META_API_VERSION", "not-a-version")
	if _, err := NewClientFromEnv(); err == nil {
		t.Fatal("invalid META_API_VERSION accepted")
	}
	t.Setenv("META_API_VERSION", "")
	client, err := NewClientFromEnv()
	if err != nil || !Configured() {
		t.Fatalf("client from env: %v", err)
	}
	if !strings.HasSuffix(client.baseURL, "/"+DefaultAPIVersion) || !strings.HasPrefix(client.baseURL, "https://graph.facebook.com/") {
		t.Fatalf("baseURL = %s", client.baseURL)
	}
}
