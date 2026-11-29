package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func newWebSocketTestServer(t *testing.T) (*jobService, *httptest.Server) {
	t.Helper()
	service := newJobService(serverOptions{token: "test-token", dataDir: t.TempDir(), maxBytes: 1 << 20})
	httpServer := httptest.NewUnstartedServer(service)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen on loopback: %v", err)
	}
	httpServer.Listener = listener
	httpServer.Start()
	t.Cleanup(func() {
		service.cancelAll()
		httpServer.Close()
	})
	return service, httpServer
}

func dialTestWebSocket(t *testing.T, serverURL, path, token string) (*websocket.Conn, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	header := make(http.Header)
	if token != "" {
		header.Set("Authorization", "Bearer "+token)
	}
	connection, response, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(serverURL, "http")+path, &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		cancel()
		if response != nil {
			t.Fatalf("websocket dial failed with HTTP %s: %v", response.Status, err)
		}
		t.Fatalf("websocket dial failed: %v", err)
	}
	t.Cleanup(func() {
		_ = connection.Close(websocket.StatusNormalClosure, "test cleanup")
		cancel()
	})
	return connection, cancel
}

func TestWebSocketRequiresBearerToken(t *testing.T) {
	_, server := newWebSocketTestServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	connection, response, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/v1/agent", nil)
	if connection != nil {
		connection.Close(websocket.StatusNormalClosure, "")
	}
	if err == nil {
		t.Fatal("unauthenticated WebSocket connection unexpectedly succeeded")
	}
	if response == nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated response = %#v, error = %v; want HTTP 401", response, err)
	}
}

func TestWebSocketPlannerExchangesRequestAndErrorResponse(t *testing.T) {
	_, server := newWebSocketTestServer(t)
	t.Setenv("OPENAI_API_KEY", "")
	connection, _ := dialTestWebSocket(t, server.URL, "/v1/agent", "test-token")
	request := map[string]string{
		"type": "plan", "requestId": "request-1", "query": "make a thumbnail", "session": "campaign-test",
	}
	if err := connection.Write(context.Background(), websocket.MessageText, mustJSON(t, request)); err != nil {
		t.Fatalf("send planner request: %v", err)
	}
	_, data, err := connection.Read(context.Background())
	if err != nil {
		t.Fatalf("read planner response: %v", err)
	}
	var response map[string]any
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatalf("decode planner response: %v", err)
	}
	if response["type"] != "plan.error" || response["requestId"] != "request-1" {
		t.Fatalf("planner response = %#v, want plan.error for request-1", response)
	}
	if !strings.Contains(response["error"].(string), "OPENAI_API_KEY is required") {
		t.Fatalf("planner error = %v, want missing API key message", response["error"])
	}
}

func TestWebSocketEventReplayAndDisconnectCleanup(t *testing.T) {
	service, server := newWebSocketTestServer(t)
	job := newServerJob(service.rootCtx, "job-websocket-test", "evuthumb", t.TempDir())
	service.mu.Lock()
	service.jobs[job.id] = job
	service.mu.Unlock()
	connection, _ := dialTestWebSocket(t, server.URL, "/v1/jobs/"+job.id+"/events?after=0", "test-token")

	_, data, err := connection.Read(context.Background())
	if err != nil {
		t.Fatalf("read replay event: %v", err)
	}
	var first jobEvent
	if err := json.Unmarshal(data, &first); err != nil {
		t.Fatalf("decode replay event: %v", err)
	}
	if first.Type != "queued" {
		t.Fatalf("first replay event = %q, want queued", first.Type)
	}

	job.setState("running", "processing")
	_, data, err = connection.Read(context.Background())
	if err != nil {
		t.Fatalf("read live event: %v", err)
	}
	var live jobEvent
	if err := json.Unmarshal(data, &live); err != nil {
		t.Fatalf("decode live event: %v", err)
	}
	if live.Type != "running" || live.Message != "processing" {
		t.Fatalf("live event = %#v, want running processing event", live)
	}

	if err := connection.Close(websocket.StatusNormalClosure, "client disconnect"); err != nil {
		t.Fatalf("close event connection: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		job.mu.Lock()
		subscribers := len(job.subscribers)
		job.mu.Unlock()
		if subscribers == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("server did not remove disconnected WebSocket subscriber")
}

func TestNodeClientConnectsToGoPlannerWebSocket(t *testing.T) {
	_, server := newWebSocketTestServer(t)
	if err := runNodeWebSocketProbe(t, server.URL, "planner", ""); err != nil {
		t.Fatalf("Node planner probe failed: %v", err)
	}
}

func TestNodeClientEventStreamDisconnectCleansUpServerSubscription(t *testing.T) {
	service, server := newWebSocketTestServer(t)
	job := newServerJob(service.rootCtx, "node-client-event-test", "evuthumb", t.TempDir())
	service.mu.Lock()
	service.jobs[job.id] = job
	service.mu.Unlock()
	if err := runNodeWebSocketProbe(t, server.URL, "events", job.id); err != nil {
		t.Fatalf("Node event stream probe failed: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		job.mu.Lock()
		subscribers := len(job.subscribers)
		job.mu.Unlock()
		if subscribers == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("Go server retained the Node client's disconnected WebSocket subscription")
}

func runNodeWebSocketProbe(t *testing.T, serverURL, mode, jobID string) error {
	t.Helper()
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is unavailable; skipping Node-to-Go WebSocket integration")
	}
	workingDir, err := os.Getwd()
	if err != nil {
		return err
	}
	clientDir := filepath.Join(workingDir, "packages", "node-client")
	if _, err := os.Stat(filepath.Join(clientDir, "node_modules", "ws")); err != nil {
		t.Skip("Node client dependencies are not installed; run npm install in packages/node-client")
	}
	probe := filepath.Join(clientDir, "test", "go-server-probe.js")
	command := exec.Command(nodePath, probe)
	command.Dir = clientDir
	command.Env = append(os.Environ(),
		"EVUEDIT_TEST_SERVER_URL="+serverURL,
		"EVUEDIT_TEST_TOKEN=test-token",
		"EVUEDIT_TEST_MODE="+mode,
		"EVUEDIT_TEST_JOB_ID="+jobID,
		"OPENAI_API_KEY=",
	)
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode test message: %v", err)
	}
	return data
}
