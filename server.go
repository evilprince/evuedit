package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"evuedit/internal/evulinkedin"
	"evuedit/internal/evumsads"
	"evuedit/internal/evutiktok"
)

const (
	defaultServerListen        = "127.0.0.1:8080"
	defaultDataDir             = "./evuedit-server-data"
	defaultMaxUpload           = int64(1024 * 1024 * 1024)
	defaultInferenceDailyLimit = 100
	jobRetention               = 24 * time.Hour
	jobResponseRetention       = time.Minute
	maxInlineResponseBytes     = 8 << 20
)

type serverOptions struct {
	listen              string
	dataDir             string
	token               string
	maxBytes            int64
	bunny               *bunnyConfig
	inferenceDailyLimit int
}

func runServer(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evuedit serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listen := fs.String("listen", defaultServerListen, "HTTP listen address")
	dataDir := fs.String("data-dir", defaultDataDir, "directory for uploaded files and generated outputs")
	token := fs.String("token", os.Getenv("EVUEDIT_SERVER_TOKEN"), "server admin bearer token (or set EVUEDIT_SERVER_TOKEN)")
	maxUpload := fs.Int64("max-upload-bytes", defaultMaxUpload, "maximum total request body size")
	inferenceDailyLimit := fs.Int("inference-daily-limit", defaultInferenceDailyLimit, "maximum inference jobs per authenticated client per UTC day")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	if strings.TrimSpace(*listen) == "" {
		return errors.New("--listen cannot be empty")
	}
	if *maxUpload < 1 {
		return errors.New("--max-upload-bytes must be positive")
	}
	if *inferenceDailyLimit < 100 {
		return errors.New("--inference-daily-limit must be at least 100")
	}
	if strings.TrimSpace(*token) == "" {
		return errors.New("set EVUEDIT_SERVER_TOKEN or pass --token before starting the server")
	}
	bunny, err := bunnyConfigFromEnv()
	if err != nil {
		return err
	}
	absDataDir, err := filepath.Abs(*dataDir)
	if err != nil {
		return fmt.Errorf("resolve data directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(absDataDir, "jobs"), 0700); err != nil {
		return fmt.Errorf("create server data directory: %w", err)
	}
	outputDir := filepath.Join(absDataDir, "evueditout")
	if err := os.MkdirAll(outputDir, 0700); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	if originalHome, err := os.UserHomeDir(); err == nil {
		if os.Getenv("EVU_REMBG_HOME") == "" {
			_ = os.Setenv("EVU_REMBG_HOME", filepath.Join(originalHome, ".local", "share", "evuedit", "rembg-models"))
		}
		if os.Getenv("EVU_REMBG_PATH") == "" {
			candidate := filepath.Join(originalHome, ".local", "share", "evuedit", "rembg-venv", "bin", "rembg")
			if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
				_ = os.Setenv("EVU_REMBG_PATH", candidate)
			}
		}
	}
	if originalHome, err := os.UserHomeDir(); err == nil {
		pinDamageRuntime(originalHome)
	}
	if err := os.Setenv("HOME", absDataDir); err != nil {
		return fmt.Errorf("set server home directory: %w", err)
	}
	service := newJobService(serverOptions{listen: *listen, dataDir: absDataDir, token: *token, maxBytes: *maxUpload, bunny: bunny, inferenceDailyLimit: *inferenceDailyLimit})
	service.start()

	server := &http.Server{
		Addr:              *listen,
		Handler:           service,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	serverErrors := make(chan error, 1)
	go func() {
		fmt.Fprintf(stdout, "evuedit server listening on %s\n", *listen)
		serverErrors <- server.ListenAndServe()
	}()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		service.cancelAll()
		return server.Shutdown(shutdownCtx)
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

type jobEvent struct {
	ID        int64     `json:"id"`
	JobID     string    `json:"jobId"`
	Type      string    `json:"type"`
	At        time.Time `json:"at"`
	State     string    `json:"state,omitempty"`
	Message   string    `json:"message,omitempty"`
	StepIndex int       `json:"stepIndex,omitempty"`
	StepID    string    `json:"stepId,omitempty"`
	Agent     string    `json:"agent,omitempty"`
	Module    string    `json:"module,omitempty"`
}

type jobView struct {
	ID              string            `json:"id"`
	Module          string            `json:"module"`
	State           string            `json:"state"`
	CreatedAt       time.Time         `json:"createdAt"`
	StartedAt       *time.Time        `json:"startedAt,omitempty"`
	FinishedAt      *time.Time        `json:"finishedAt,omitempty"`
	CancelRequested bool              `json:"cancelRequested,omitempty"`
	Error           string            `json:"error,omitempty"`
	ResultFiles     []string          `json:"resultFiles,omitempty"`
	ResultURLs      map[string]string `json:"resultUrls,omitempty"`
}

type jobResponse struct {
	JobID      string            `json:"jobId"`
	Answer     string            `json:"answer"`
	RawData    any               `json:"rawData"`
	Files      []jobResponseFile `json:"files"`
	ExpiresAt  time.Time         `json:"expiresAt"`
	inlineText bool              `json:"-"`
}

type jobResponseFile struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	MediaType string `json:"mediaType"`
	Size      int64  `json:"size"`
}

type serverJob struct {
	mu              sync.Mutex
	id              string
	module          string
	ownerTokenID    string
	credentials     *jobCredentials // memory only; cleared after the run
	state           string
	createdAt       time.Time
	startedAt       *time.Time
	finishedAt      *time.Time
	cancelRequested bool
	errMessage      string
	resultFiles     []string
	resultURLs      map[string]string
	response        *jobResponse
	responseExpires time.Time
	workspace       string
	ctx             context.Context
	cancel          context.CancelFunc
	eventSequence   int64
	events          []jobEvent
	subscribers     map[chan jobEvent]struct{}
}

type serverJobExecutionKey struct{}

func newServerJob(parent context.Context, id, module, workspace string) *serverJob {
	ctx, cancel := context.WithCancel(parent)
	job := &serverJob{
		id: id, module: module, state: "queued", createdAt: time.Now().UTC(),
		workspace: workspace, ctx: ctx, cancel: cancel,
		subscribers: make(map[chan jobEvent]struct{}),
	}
	job.publishLocked("queued", "Job accepted", "queued")
	return job
}

func (j *serverJob) publishLocked(eventType, message, state string) {
	j.eventSequence++
	event := jobEvent{ID: j.eventSequence, JobID: j.id, Type: eventType, At: time.Now().UTC(), State: state, Message: message}
	j.events = append(j.events, event)
	if len(j.events) > 128 {
		j.events = append([]jobEvent(nil), j.events[len(j.events)-128:]...)
	}
	for subscriber := range j.subscribers {
		select {
		case subscriber <- event:
		default:
			select {
			case <-subscriber:
			default:
			}
			select {
			case subscriber <- event:
			default:
			}
		}
	}
}

func (j *serverJob) publish(eventType, message string) {
	j.mu.Lock()
	j.publishLocked(eventType, message, j.state)
	j.mu.Unlock()
}

func (j *serverJob) setState(state, message string) {
	j.mu.Lock()
	j.state = state
	if state == "running" {
		now := time.Now().UTC()
		j.startedAt = &now
	}
	if state == "succeeded" || state == "failed" || state == "canceled" {
		now := time.Now().UTC()
		j.finishedAt = &now
	}
	j.publishLocked(state, message, state)
	j.mu.Unlock()
}

func (j *serverJob) snapshot() jobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	return jobView{
		ID: j.id, Module: j.module, State: j.state, CreatedAt: j.createdAt,
		StartedAt: j.startedAt, FinishedAt: j.finishedAt, CancelRequested: j.cancelRequested,
		Error: j.errMessage, ResultFiles: append([]string(nil), j.resultFiles...), ResultURLs: cloneStringMap(j.resultURLs),
	}
}

func (j *serverJob) requestCancel() (string, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state == "succeeded" || j.state == "failed" || j.state == "canceled" {
		return j.state, false
	}
	j.cancelRequested = true
	j.cancel()
	j.publishLocked("cancel_requested", "Cancellation requested", j.state)
	return j.state, true
}

func (j *serverJob) begin() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.cancelRequested || j.ctx.Err() != nil {
		j.state = "canceled"
		now := time.Now().UTC()
		j.finishedAt = &now
		j.publishLocked("canceled", "Job canceled before processing", "canceled")
		return false
	}
	j.state = "running"
	now := time.Now().UTC()
	j.startedAt = &now
	j.publishLocked("running", "Processing started", "running")
	return true
}

func (j *serverJob) setError(message string) {
	j.mu.Lock()
	j.errMessage = message
	j.mu.Unlock()
}

func (j *serverJob) setResults(names []string) {
	j.mu.Lock()
	j.resultFiles = append([]string(nil), names...)
	j.mu.Unlock()
}

func (j *serverJob) setResultURLs(urls map[string]string) {
	j.mu.Lock()
	j.resultURLs = cloneStringMap(urls)
	j.mu.Unlock()
}

func (j *serverJob) setResponse(response jobResponse, expires time.Time) {
	j.mu.Lock()
	j.response = &response
	j.responseExpires = expires
	j.mu.Unlock()
	time.AfterFunc(time.Until(expires), func() {
		j.mu.Lock()
		if !time.Now().Before(j.responseExpires) {
			j.response = nil
		}
		j.mu.Unlock()
	})
}

func (j *serverJob) takeResponse(now time.Time) (*jobResponse, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.response == nil || !now.Before(j.responseExpires) {
		j.response = nil
		return nil, false
	}
	response := *j.response
	response.ExpiresAt = j.responseExpires
	j.response = nil
	return &response, true
}

func cloneStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	copyValues := make(map[string]string, len(values))
	for key, value := range values {
		copyValues[key] = value
	}
	return copyValues
}

func (j *serverJob) subscribe(after int64) ([]jobEvent, chan jobEvent, func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	ch := make(chan jobEvent, 64)
	j.subscribers[ch] = struct{}{}
	var replay []jobEvent
	for _, event := range j.events {
		if event.ID > after {
			replay = append(replay, event)
		}
	}
	return replay, ch, func() {
		j.mu.Lock()
		delete(j.subscribers, ch)
		close(ch)
		j.mu.Unlock()
	}
}

type jobService struct {
	options             serverOptions
	outputDir           string
	tools               map[string]Tool
	modules             map[string]plannerTool
	queue               chan *serverJob
	rootCtx             context.Context
	cancel              context.CancelFunc
	mu                  sync.RWMutex
	plannerMu           sync.Mutex
	jobs                map[string]*serverJob
	tokenMu             sync.RWMutex
	issuedTokens        map[string]issuedToken
	tokenStoreErr       error
	inferenceDailyLimit int
	inferenceUsageMu    sync.Mutex
	inferenceUsageDate  string
	inferenceUsage      map[string]int
	statsMu             sync.RWMutex
	statsStartedAt      time.Time
	statsByPrincipal    map[string]*tokenUsageStats
}

type providerTokenStats struct {
	Queries      int64 `json:"queries"`
	Requests     int64 `json:"requests"`
	InputTokens  int64 `json:"inputTokens"`
	OutputTokens int64 `json:"outputTokens"`
}

type huggingFaceTokenStats struct {
	FallbackQueries        int64 `json:"fallbackQueries"`
	FallbackRequests       int64 `json:"fallbackRequests"`
	InputTokens            int64 `json:"inputTokens"`
	OutputTokens           int64 `json:"outputTokens"`
	ImageInferenceRequests int64 `json:"imageInferenceRequests"`
	TextGenerationRequests int64 `json:"textGenerationRequests"`
}

type tokenUsageStats struct {
	Queries     int64                 `json:"queries"`
	OpenAI      providerTokenStats    `json:"openai"`
	HuggingFace huggingFaceTokenStats `json:"huggingFace"`
}

type tokenStatsResponse struct {
	Scope       string          `json:"scope"`
	PrincipalID string          `json:"principalId"`
	StartedAt   time.Time       `json:"startedAt"`
	Stats       tokenUsageStats `json:"stats"`
}

func newJobService(options serverOptions) *jobService {
	if options.inferenceDailyLimit < 1 {
		options.inferenceDailyLimit = defaultInferenceDailyLimit
	}
	ctx, cancel := context.WithCancel(context.Background())
	toolMap := make(map[string]Tool, len(tools))
	for _, tool := range tools {
		toolMap[tool.Name()] = tool
	}
	service := &jobService{
		options:   options,
		outputDir: filepath.Join(options.dataDir, "evueditout"),
		tools:     toolMap, modules: make(map[string]plannerTool),
		queue: make(chan *serverJob, 32), rootCtx: ctx, cancel: cancel,
		jobs: make(map[string]*serverJob), issuedTokens: make(map[string]issuedToken),
		inferenceDailyLimit: options.inferenceDailyLimit,
		inferenceUsage:      make(map[string]int),
		statsStartedAt:      time.Now().UTC(),
		statsByPrincipal:    make(map[string]*tokenUsageStats),
	}
	service.tokenStoreErr = service.loadIssuedTokens()
	for _, module := range plannerModules {
		definitions, err := loadPlannerTools(module.Name)
		if err == nil && len(definitions) > 0 {
			service.modules[module.Name] = definitions[0]
		}
	}
	return service
}

func (s *jobService) start() {
	go s.worker()
	go s.cleanupLoop()
}

func (s *jobService) cancelAll() {
	s.cancel()
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, job := range s.jobs {
		job.requestCancel()
	}
}

func (s *jobService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		if r.Method != http.MethodGet {
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/v1/") {
		writeAPIError(w, http.StatusNotFound, "not_found", "route not found")
		return
	}
	if r.URL.Path == "/v1/admin/tokens" || strings.HasPrefix(r.URL.Path, "/v1/admin/tokens/") {
		s.adminTokens(w, r)
		return
	}
	principal, ok := s.authenticatedPrincipal(r)
	if !ok {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeAPIError(w, http.StatusUnauthorized, "unauthorized", "valid bearer token required")
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), authPrincipalContextKey{}, principal))
	switch r.URL.Path {
	case "/v1/health":
		if r.Method != http.MethodGet {
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "dependencies": dependencyStatus()})
	case "/v1/capabilities":
		if r.Method != http.MethodGet {
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
			return
		}
		s.capabilities(w)
	case "/v1/stats":
		if r.Method != http.MethodGet {
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
			return
		}
		if principal != "admin" {
			writeAPIError(w, http.StatusForbidden, "admin_required", "server admin token required")
			return
		}
		s.tokenStats(w, r)
	case "/v1/jobs":
		if r.Method != http.MethodPost {
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use POST")
			return
		}
		s.submit(w, r)
	case "/v1/agent":
		if r.Method != http.MethodGet {
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use a WebSocket connection")
			return
		}
		s.planAgent(w, r)
	default:
		s.routeJob(w, r)
	}
}

func (s *jobService) tokenStats(w http.ResponseWriter, r *http.Request) {
	s.writeTokenStats(w, requestPrincipal(r.Context()))
}

func (s *jobService) writeTokenStats(w http.ResponseWriter, principal string) {
	s.statsMu.RLock()
	stats := tokenUsageStats{}
	if existing := s.statsByPrincipal[principal]; existing != nil {
		stats = *existing
	}
	startedAt := s.statsStartedAt
	s.statsMu.RUnlock()
	writeJSON(w, http.StatusOK, tokenStatsResponse{
		Scope: "since_server_start", PrincipalID: principal, StartedAt: startedAt, Stats: stats,
	})
}

func (s *jobService) recordAgentQuery(principal string) {
	s.statsMu.Lock()
	defer s.statsMu.Unlock()
	stats := s.statsForPrincipalLocked(principal)
	stats.Queries++
}

func (s *jobService) plannerUsageFor(principal string) *plannerUsageRecorder {
	return &plannerUsageRecorder{
		huggingFace: func(inputTokens, outputTokens int64) {
			s.statsMu.Lock()
			defer s.statsMu.Unlock()
			stats := s.statsForPrincipalLocked(principal)
			stats.HuggingFace.FallbackQueries++
			stats.HuggingFace.FallbackRequests++
			stats.HuggingFace.InputTokens += inputTokens
			stats.HuggingFace.OutputTokens += outputTokens
		},
		huggingFacePlanner: func(inputTokens, outputTokens int64) {
			s.statsMu.Lock()
			defer s.statsMu.Unlock()
			stats := s.statsForPrincipalLocked(principal)
			stats.HuggingFace.TextGenerationRequests++
			stats.HuggingFace.InputTokens += inputTokens
			stats.HuggingFace.OutputTokens += outputTokens
		},
	}
}

func (s *jobService) statsForPrincipalLocked(principal string) *tokenUsageStats {
	stats := s.statsByPrincipal[principal]
	if stats == nil {
		stats = &tokenUsageStats{}
		s.statsByPrincipal[principal] = stats
	}
	return stats
}

func bearerToken(r *http.Request) string {
	const prefix = "Bearer "
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, prefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(header, prefix))
}

func (s *jobService) adminAuthorized(r *http.Request) bool {
	provided := bearerToken(r)
	return len(provided) == len(s.options.token) && subtle.ConstantTimeCompare([]byte(provided), []byte(s.options.token)) == 1
}

func (s *jobService) authenticatedPrincipal(r *http.Request) (string, bool) {
	provided := bearerToken(r)
	if provided == "" {
		return "", false
	}
	if len(provided) == len(s.options.token) && subtle.ConstantTimeCompare([]byte(provided), []byte(s.options.token)) == 1 {
		return "admin", true
	}
	providedHash := tokenHash(provided)
	s.tokenMu.RLock()
	defer s.tokenMu.RUnlock()
	if s.tokenStoreErr != nil {
		return "", false
	}
	now := time.Now().UTC()
	for _, record := range s.issuedTokens {
		if record.RevokedAt != nil || !now.Before(record.ExpiresAt) {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(providedHash), []byte(record.Hash)) == 1 {
			return record.ID, true
		}
	}
	return "", false
}

func (s *jobService) issuedTokenPrincipal(token string) (string, bool) {
	if token == "" || len(token) > 256 {
		return "", false
	}
	providedHash := tokenHash(token)
	s.tokenMu.RLock()
	defer s.tokenMu.RUnlock()
	if s.tokenStoreErr != nil {
		return "", false
	}
	now := time.Now().UTC()
	for _, record := range s.issuedTokens {
		if record.RevokedAt != nil || !now.Before(record.ExpiresAt) {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(providedHash), []byte(record.Hash)) == 1 {
			return record.ID, true
		}
	}
	return "", false
}

func (s *jobService) capabilities(w http.ResponseWriter) {
	type moduleCapability struct {
		Name        string        `json:"name"`
		Description string        `json:"description"`
		Tools       []plannerTool `json:"tools"`
	}
	capabilities := make([]moduleCapability, 0, len(plannerModules))
	for _, module := range plannerModules {
		if module.Name == "evuinference" {
			enabled, err := anyInferenceCapabilityEnabled()
			if err != nil {
				writeAPIError(w, http.StatusInternalServerError, "capabilities_error", err.Error())
				return
			}
			if !enabled {
				continue
			}
		}
		if module.Name == "evulinkedin" && !evulinkedin.Configured() {
			continue // advertised only when this server has LINKEDIN_ACCESS_TOKEN
		}
		if module.Name == "evumsads" && !evumsads.Configured() {
			continue // advertised only when this server has MSADS_ACCESS_TOKEN and MSADS_DEVELOPER_TOKEN
		}
		if module.Name == "evutiktok" && !evutiktok.Configured() {
			continue // advertised only when this server has TIKTOK_ACCESS_TOKEN
		}
		if module.Name == "evudamage" && !damageRuntimeAvailable() {
			continue // advertised only when this server has the damage runtime and weights
		}
		definitions, err := loadPlannerTools(module.Name)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "capabilities_error", err.Error())
			return
		}
		capabilities = append(capabilities, moduleCapability{Name: module.Name, Description: module.Description, Tools: definitions})
	}
	writeJSON(w, http.StatusOK, map[string]any{"apiVersion": "v1", "modules": capabilities})
}

type agentPlanRequest struct {
	Type      string   `json:"type"`
	RequestID string   `json:"requestId"`
	Query     string   `json:"query"`
	UserToken string   `json:"userToken,omitempty"`
	Session   string   `json:"session,omitempty"`
	Modules   string   `json:"modules,omitempty"`
	Agent     string   `json:"agent,omitempty"`
	Agents    []string `json:"agents,omitempty"`
	Model     string   `json:"model,omitempty"`
}

type agentSuggestRequest struct {
	Type             string        `json:"type"`
	RequestID        string        `json:"requestId"`
	Query            string        `json:"query"`
	AgentDescription string        `json:"agentDescription"`
	Tools            []plannerTool `json:"tools"`
}

func (s *jobService) planAgent(w http.ResponseWriter, r *http.Request) {
	connection, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer connection.Close(websocket.StatusNormalClosure, "")
	connection.SetReadLimit(1 << 20)
	ctx := r.Context()
	_, data, err := connection.Read(ctx)
	if err != nil {
		return
	}
	var envelope struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		_ = writeAgentMessage(ctx, connection, map[string]string{"type": "plan.error", "error": "message must be a JSON plan request"})
		return
	}
	if envelope.Type == "suggest" {
		var request agentSuggestRequest
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			_ = writeAgentMessage(ctx, connection, map[string]string{"type": "suggest.error", "error": "suggest request accepts only type, requestId, query, agentDescription, and tools"})
			return
		}
		var trailing json.RawMessage
		if err := decoder.Decode(&trailing); err != io.EOF {
			_ = writeAgentMessage(ctx, connection, map[string]string{"type": "suggest.error", "requestId": request.RequestID, "error": "suggest request must contain one JSON object"})
			return
		}
		s.planExternalTools(w, r, connection, request)
		return
	}
	var request agentPlanRequest
	if err := json.Unmarshal(data, &request); err != nil {
		_ = writeAgentMessage(ctx, connection, map[string]string{"type": "plan.error", "error": "message must be a JSON plan request"})
		return
	}
	if request.Type != "plan" || strings.TrimSpace(request.RequestID) == "" || strings.TrimSpace(request.Query) == "" {
		_ = writeAgentMessage(ctx, connection, map[string]string{"type": "plan.error", "requestId": request.RequestID, "error": "type=plan, requestId, and query are required"})
		return
	}
	principal := requestPrincipal(r.Context())
	if request.UserToken != "" {
		if principal != "admin" {
			_ = writeAgentMessage(ctx, connection, map[string]string{"type": "plan.error", "requestId": request.RequestID, "error": "userToken delegation is allowed only with the server admin credential"})
			return
		}
		if len(request.UserToken) > 256 {
			_ = writeAgentMessage(ctx, connection, map[string]string{"type": "plan.error", "requestId": request.RequestID, "error": "userToken is invalid or expired"})
			return
		}
		delegatedPrincipal, ok := s.issuedTokenPrincipal(request.UserToken)
		if !ok {
			_ = writeAgentMessage(ctx, connection, map[string]string{"type": "plan.error", "requestId": request.RequestID, "error": "userToken is invalid or expired"})
			return
		}
		principal = delegatedPrincipal
	}
	s.recordAgentQuery(principal)
	usage := s.plannerUsageFor(principal)
	var plannedWorkflow []workflowStepSpec
	var plannedAgents []string
	usage.workflowSteps = &plannedWorkflow
	usage.selectedAgents = &plannedAgents
	args := make([]string, 0, 8)
	if request.Session != "" {
		args = append(args, "--session", scopedPlannerSession(principal, request.Session))
	}
	if request.Modules != "" {
		args = append(args, "--module", request.Modules)
	}
	if request.Agent != "" && len(request.Agents) > 0 {
		_ = writeAgentMessage(ctx, connection, map[string]string{"type": "plan.error", "requestId": request.RequestID, "error": "provide either agent or agents, not both"})
		return
	}
	if request.Agent != "" {
		args = append(args, "--agent", request.Agent)
	}
	if len(request.Agents) > 0 {
		args = append(args, "--agents", strings.Join(request.Agents, ","))
	}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	args = append(args, "--query", request.Query)
	var output, diagnostics bytes.Buffer
	// Session files are shared by requests using the same name. Serialize planner
	// turns so concurrent requests cannot overwrite each other's history.
	s.plannerMu.Lock()
	planErr := runEvuaiWithUsage(args, &output, &diagnostics, usage)
	s.plannerMu.Unlock()
	if planErr != nil {
		message := planErr.Error()
		if diagnostics.Len() > 0 {
			message += ": " + strings.TrimSpace(diagnostics.String())
		}
		_ = writeAgentMessage(ctx, connection, map[string]string{"type": "plan.error", "requestId": request.RequestID, "error": message})
		return
	}
	result := map[string]any{"type": "plan.result", "requestId": request.RequestID, "output": output.String()}
	if len(plannedWorkflow) > 0 {
		result["steps"] = plannedWorkflow
	}
	if len(plannedAgents) > 0 {
		result["agents"] = plannedAgents
	}
	_ = writeAgentMessage(ctx, connection, result)
}

func (s *jobService) planExternalTools(w http.ResponseWriter, r *http.Request, connection *websocket.Conn, request agentSuggestRequest) {
	ctx := r.Context()
	fail := func(err string) {
		_ = writeAgentMessage(ctx, connection, map[string]string{"type": "suggest.error", "requestId": request.RequestID, "error": err})
	}
	if strings.TrimSpace(request.RequestID) == "" || strings.TrimSpace(request.Query) == "" || strings.TrimSpace(request.AgentDescription) == "" {
		fail("type=suggest, requestId, query, agentDescription, and tools are required")
		return
	}
	if len(request.Query) > 16000 || len(request.AgentDescription) > 8000 {
		fail("query or agentDescription exceeds the allowed size")
		return
	}
	if err := validateExternalSuggestionTools(request.Tools); err != nil {
		fail(err.Error())
		return
	}
	if len(request.Tools) > 0 {
		total := 0
		for _, tool := range request.Tools {
			total += len(tool.Description) + len(tool.Parameters)
		}
		if total > 512*1024 {
			fail("function tool schemas exceed the allowed size")
			return
		}
	}
	if _, err := plannerTextCapability(); err != nil {
		fail(err.Error())
		return
	}
	principal := requestPrincipal(r.Context())
	s.recordAgentQuery(principal)
	usage := s.plannerUsageFor(principal)
	suggestions, output, err := suggestExternalTools(request.Query, request.AgentDescription, request.Tools, usage)
	if err != nil {
		fail(err.Error())
		return
	}
	_ = writeAgentMessage(ctx, connection, map[string]any{"type": "suggest.result", "requestId": request.RequestID, "suggestions": suggestions, "output": output})
}

func writeAgentMessage(ctx context.Context, connection *websocket.Conn, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return connection.Write(writeCtx, websocket.MessageText, data)
}

func (s *jobService) submit(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > s.options.maxBytes {
		writeAPIError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "request exceeds configured upload limit")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.options.maxBytes)
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		writeAPIError(w, http.StatusUnsupportedMediaType, "invalid_content_type", "submit jobs as multipart/form-data")
		return
	}
	reader, err := r.MultipartReader()
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_multipart", err.Error())
		return
	}
	id, err := newJobID()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "job_id_error", "could not create job id")
		return
	}
	workspace := filepath.Join(s.options.dataDir, "jobs", id)
	if err := os.Mkdir(workspace, 0700); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "storage_error", "could not create job workspace")
		return
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(workspace)
		}
	}()
	module := ""
	moduleSeen := false
	optionsJSON := "{}"
	optionsSeen := false
	var credentials *jobCredentials
	uploads := make(map[string]string)
	for partCount := 0; ; partCount++ {
		part, partErr := reader.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_multipart", partErr.Error())
			return
		}
		if partCount >= 16 {
			part.Close()
			writeAPIError(w, http.StatusBadRequest, "too_many_parts", "a job may contain at most 16 multipart fields")
			return
		}
		field := part.FormName()
		if part.FileName() == "" {
			value, readErr := io.ReadAll(io.LimitReader(part, 1<<20+1))
			part.Close()
			if readErr != nil || len(value) > 1<<20 {
				writeAPIError(w, http.StatusBadRequest, "field_too_large", "multipart text fields are limited to 1 MiB")
				return
			}
			switch field {
			case "module":
				if moduleSeen {
					writeAPIError(w, http.StatusBadRequest, "duplicate_field", "module may be provided once")
					return
				}
				moduleSeen = true
				module = strings.TrimSpace(string(value))
			case "options":
				if optionsSeen {
					writeAPIError(w, http.StatusBadRequest, "duplicate_field", "options may be provided once")
					return
				}
				optionsSeen = true
				optionsJSON = string(value)
			case "credentials":
				if requestPrincipal(r.Context()) != "admin" {
					writeAPIError(w, http.StatusForbidden, "credentials_not_allowed", "credentials may be sent only with the server admin token")
					return
				}
				if credentials != nil {
					writeAPIError(w, http.StatusBadRequest, "duplicate_field", "credentials may be provided once")
					return
				}
				parsed, parseErr := parseJobCredentials(value)
				if parseErr != nil {
					writeAPIError(w, http.StatusBadRequest, "invalid_credentials", parseErr.Error())
					return
				}
				credentials = parsed
			default:
				writeAPIError(w, http.StatusBadRequest, "unknown_field", fmt.Sprintf("unknown multipart field %q", field))
				return
			}
			continue
		}
		if _, duplicate := uploads[field]; duplicate {
			part.Close()
			writeAPIError(w, http.StatusBadRequest, "duplicate_file", fmt.Sprintf("file field %q may be uploaded once", field))
			return
		}
		if !isUploadOption(field) {
			part.Close()
			writeAPIError(w, http.StatusBadRequest, "unknown_file_field", fmt.Sprintf("file field %q is not supported for module %q", field, module))
			return
		}
		filename := filepath.Base(part.FileName())
		ext := strings.ToLower(filepath.Ext(filename))
		if len(ext) > 12 || strings.ContainsAny(ext, `/\\`) {
			part.Close()
			writeAPIError(w, http.StatusBadRequest, "invalid_filename", "uploaded file extension is invalid")
			return
		}
		target := filepath.Join(workspace, id+"-"+field+ext)
		file, createErr := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if createErr != nil {
			part.Close()
			writeAPIError(w, http.StatusInternalServerError, "storage_error", "could not store uploaded file")
			return
		}
		_, copyErr := io.Copy(file, part)
		closeErr := file.Close()
		part.Close()
		if copyErr != nil || closeErr != nil {
			writeAPIError(w, http.StatusBadRequest, "upload_error", "could not read uploaded file")
			return
		}
		uploads[field] = target
	}
	if module == "" {
		writeAPIError(w, http.StatusBadRequest, "missing_module", "multipart field module is required")
		return
	}
	if credentials != nil && module != credentials.module() {
		writeAPIError(w, http.StatusBadRequest, "invalid_credentials", "these credentials apply only to the "+credentials.module()+" module")
		return
	}
	isWorkflow := module == workflowModuleName
	_, exists := s.tools[module]
	if !isWorkflow && (!exists || s.modules[module].Name == "") {
		writeAPIError(w, http.StatusBadRequest, "unknown_module", fmt.Sprintf("unknown module %q", module))
		return
	}
	for field := range uploads {
		if isWorkflow && field == "file" {
			continue
		}
		if isWorkflow || !allowedUploadField(module, field, s.modules) {
			writeAPIError(w, http.StatusBadRequest, "unknown_file_field", fmt.Sprintf("file field %q is not supported for module %q", field, module))
			return
		}
	}
	var options map[string]json.RawMessage
	if err := json.Unmarshal([]byte(optionsJSON), &options); err != nil || options == nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_options", "options must be a JSON object")
		return
	}
	if _, ok := uploads["file"]; !ok && (isWorkflow || moduleRequiresFile(module, s.modules[module], options)) {
		writeAPIError(w, http.StatusBadRequest, "missing_file", "upload the primary input using the file field")
		return
	}
	var toolArgs []string
	var workflow workflowExecution
	if isWorkflow {
		workflow, err = s.prepareWorkflow(json.RawMessage(optionsJSON), uploads["file"], id)
	} else {
		definition := s.modules[module]
		if module == "evuinference" {
			definition, err = inferenceJobDefinition(options)
		}
		if err == nil {
			toolArgs, err = buildJobArgs(module, options, uploads, definition, s.outputDir, id)
		}
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_options", err.Error())
		return
	}
	job := newServerJob(s.rootCtx, id, module, workspace)
	job.ownerTokenID = requestPrincipal(r.Context())
	job.credentials = credentials
	optionsData, err := json.Marshal(map[string][]string{"args": toolArgs})
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "options_error", "could not encode validated job options")
		return
	}
	optionsFilename := "options.json"
	if isWorkflow {
		optionsData, err = json.Marshal(workflow)
		optionsFilename = "workflow.json"
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "options_error", "could not encode validated workflow")
			return
		}
	}
	if err := os.WriteFile(filepath.Join(workspace, optionsFilename), optionsData, 0600); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "storage_error", "could not save job options")
		return
	}
	if module == "evuinference" {
		if err := s.reserveInferenceUsage(requestPrincipal(r.Context())); err != nil {
			status := http.StatusTooManyRequests
			code := "inference_daily_limit"
			if !errors.Is(err, errInferenceLimitReached) {
				status = http.StatusInternalServerError
				code = "inference_usage_error"
			}
			writeAPIError(w, status, code, err.Error())
			return
		}
	}
	s.mu.Lock()
	s.jobs[id] = job
	s.mu.Unlock()
	select {
	case s.queue <- job:
		cleanup = false
		writeJSON(w, http.StatusAccepted, job.snapshot())
	default:
		s.mu.Lock()
		delete(s.jobs, id)
		s.mu.Unlock()
		if module == "evuinference" {
			_ = s.releaseInferenceUsage(requestPrincipal(r.Context()))
		}
		writeAPIError(w, http.StatusServiceUnavailable, "queue_full", "job queue is full; retry later")
	}
}

var errInferenceLimitReached = errors.New("inference daily limit reached")

type inferenceUsageFile struct {
	Date  string         `json:"date"`
	Users map[string]int `json:"users"`
}

func (s *jobService) reserveInferenceUsage(principal string) error {
	if principal == "admin" {
		return nil
	}
	limit := s.inferenceLimitForPrincipal(principal)
	s.inferenceUsageMu.Lock()
	defer s.inferenceUsageMu.Unlock()
	if err := s.loadInferenceUsageLocked(); err != nil {
		return err
	}
	if s.inferenceUsage[principal] >= limit {
		return fmt.Errorf("%w: %d jobs per client per UTC day", errInferenceLimitReached, limit)
	}
	s.inferenceUsage[principal]++
	if err := s.saveInferenceUsageLocked(); err != nil {
		s.inferenceUsage[principal]--
		return err
	}
	return nil
}

func (s *jobService) releaseInferenceUsage(principal string) error {
	if principal == "admin" {
		return nil
	}
	s.inferenceUsageMu.Lock()
	defer s.inferenceUsageMu.Unlock()
	if err := s.loadInferenceUsageLocked(); err != nil {
		return err
	}
	if s.inferenceUsage[principal] > 0 {
		s.inferenceUsage[principal]--
	}
	return s.saveInferenceUsageLocked()
}

func (s *jobService) inferenceLimitForPrincipal(principal string) int {
	if principal == "admin" {
		return 0 // The admin credential is not subject to client inference quotas.
	}
	s.tokenMu.RLock()
	defer s.tokenMu.RUnlock()
	if record, ok := s.issuedTokens[principal]; ok && record.InferenceDailyLimit >= 100 {
		return record.InferenceDailyLimit
	}
	return s.inferenceDailyLimit
}

func (s *jobService) loadInferenceUsageLocked() error {
	today := time.Now().UTC().Format("2006-01-02")
	if s.inferenceUsageDate == today {
		return nil
	}
	path := filepath.Join(s.options.dataDir, "inference-usage.json")
	data, err := os.ReadFile(path)
	if err == nil {
		var stored inferenceUsageFile
		if err := json.Unmarshal(data, &stored); err != nil {
			return fmt.Errorf("read inference usage records: %w", err)
		}
		if stored.Date == today && stored.Users != nil {
			s.inferenceUsageDate = today
			s.inferenceUsage = stored.Users
			return nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read inference usage records: %w", err)
	}
	s.inferenceUsageDate = today
	s.inferenceUsage = make(map[string]int)
	return s.saveInferenceUsageLocked()
}

func (s *jobService) saveInferenceUsageLocked() error {
	data, err := json.Marshal(inferenceUsageFile{Date: s.inferenceUsageDate, Users: s.inferenceUsage})
	if err != nil {
		return fmt.Errorf("encode inference usage records: %w", err)
	}
	path := filepath.Join(s.options.dataDir, "inference-usage.json")
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0600); err != nil {
		return fmt.Errorf("write inference usage records: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		os.Remove(temporary)
		return fmt.Errorf("replace inference usage records: %w", err)
	}
	return nil
}

func allowedUploadField(module, field string, schemas map[string]plannerTool) bool {
	if field != "file" && field != "logo" && field != "compare_file" && field != "foreground" && field != "headlines_file" && field != "content_file" && field != "profile_lut" {
		return false
	}
	if module == "evuinference" {
		definitions, err := loadPlannerTools(module)
		if err != nil {
			return false
		}
		for _, definition := range definitions {
			if plannerToolHasProperty(definition, field) {
				return true
			}
		}
		return false
	}
	definition := schemas[module]
	return plannerToolHasProperty(definition, field)
}

func plannerToolHasProperty(definition plannerTool, property string) bool {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(definition.Parameters, &schema) != nil {
		return false
	}
	_, ok := schema.Properties[property]
	return ok
}

func toolRequiresProperty(definition plannerTool, property string) bool {
	var schema struct {
		Required []string `json:"required"`
	}
	if json.Unmarshal(definition.Parameters, &schema) != nil {
		return true
	}
	for _, required := range schema.Required {
		if required == property {
			return true
		}
	}
	return false
}

func moduleRequiresFile(module string, definition plannerTool, options map[string]json.RawMessage) bool {
	if module == "evumarketing" {
		var action string
		if json.Unmarshal(options["action"], &action) == nil {
			return action == "generate_and_upload_assets"
		}
		return false
	}
	return toolRequiresProperty(definition, "file")
}

func buildJobArgs(module string, options map[string]json.RawMessage, uploads map[string]string, definition plannerTool, outputDir, jobID string) ([]string, error) {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(definition.Parameters, &schema); err != nil {
		return nil, fmt.Errorf("invalid embedded tool schema: %w", err)
	}
	for key := range options {
		if _, ok := schema.Properties[key]; !ok {
			return nil, fmt.Errorf("option %q is not supported by module %q", key, module)
		}
		// A planner may make up a file name. When that field was uploaded, the
		// upload replaces the value below, so the path is never used.
		if _, uploaded := uploads[key]; isUploadOption(key) && !uploaded && !bytes.Equal(bytes.TrimSpace(options[key]), []byte("null")) {
			return nil, fmt.Errorf("%q must be supplied as a multipart file upload, not as an option path", key)
		}
		if key == "input_dir" && !bytes.Equal(bytes.TrimSpace(options[key]), []byte("null")) {
			return nil, errors.New("folder uploads are not available yet; submit one file per job")
		}
		if key == "output_dir" && !bytes.Equal(bytes.TrimSpace(options[key]), []byte("null")) {
			return nil, errors.New("output_dir is managed by the server")
		}
	}
	for field, localPath := range uploads {
		if _, ok := schema.Properties[field]; !ok {
			return nil, fmt.Errorf("file field %q is not supported by module %q", field, module)
		}
		_ = localPath
	}
	if _, ok := uploads["file"]; !ok && moduleRequiresFile(module, definition, options) {
		return nil, errors.New("file upload is required")
	}
	properties := make([]string, 0, len(options)+len(uploads)+2)
	for key := range options {
		properties = append(properties, key)
	}
	for key := range uploads {
		properties = append(properties, key)
	}
	if _, hasOutput := schema.Properties["output"]; hasOutput {
		// A planner may name a text answer after its format, such as answer.json; text jobs write .txt.
		if module == "evuinference" && isTextCapability(options["capability"]) {
			var name string
			if json.Unmarshal(options["output"], &name) == nil && !strings.EqualFold(filepath.Ext(name), ".txt") {
				delete(options, "output")
			}
		}
		if raw, exists := options["output"]; !exists || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			ext := filepath.Ext(uploads["file"])
			if formatRaw := options["format"]; len(formatRaw) > 0 {
				var format string
				_ = json.Unmarshal(formatRaw, &format)
				switch strings.ToLower(format) {
				case "jpg", "jpeg":
					ext = ".jpg"
				case "png":
					ext = ".png"
				case "webp":
					ext = ".webp"
				}
			}
			if module == "preset" || module == "evumotion" {
				ext = ".mp4"
			} else if module == "evuthumb" {
				ext = ".jpg"
			} else if module == "evubgrm" {
				ext = ".png"
			} else if module == "evumeta" || module == "evulinkedin" || module == "evutiktok" || module == "evumsads" || module == "evuanalytics" {
				ext = ".json"
			} else if module == "evuinference" {
				ext = ".png"
				if raw := options["capability"]; len(raw) > 0 {
					var capability string
					_ = json.Unmarshal(raw, &capability)
					if isTextCapability(options["capability"]) {
						ext = ".txt"
					} else if capability == "image_to_video" {
						ext = ".mp4"
					}
				}
			}
			if ext == "" {
				ext = ".jpg"
			}
			outputName := "output" + ext
			if module == "evudamage" {
				outputName = "output" // evudamage appends .json and -annotated.jpg itself
			}
			options["output"], _ = json.Marshal(outputName)
			properties = append(properties, "output")
		}
	}
	if _, hasOutDir := schema.Properties["output_dir"]; hasOutDir {
		options["output_dir"], _ = json.Marshal(outputDir)
		properties = append(properties, "output_dir")
	}
	sort.Strings(properties)
	args := make([]string, 0, len(properties)*2)
	seen := make(map[string]bool, len(properties))
	for _, key := range properties {
		if seen[key] {
			continue
		}
		seen[key] = true
		raw, hasOption := options[key]
		if filePath, hasFile := uploads[key]; hasFile {
			raw, _ = json.Marshal(filePath)
			hasOption = true
		}
		if !hasOption || len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			continue
		}
		var value any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return nil, fmt.Errorf("option %q is not valid JSON", key)
		}
		flag := "--" + strings.ReplaceAll(key, "_", "-")
		switch typed := value.(type) {
		case string:
			if key == "output" {
				if filepath.Base(typed) != typed || typed == "." || typed == ".." || strings.ContainsAny(typed, `/\\`) {
					return nil, errors.New("output must be a filename only")
				}
				if module == "evudamage" {
					switch strings.ToLower(filepath.Ext(typed)) { // a base name, not a file name
					case ".jpg", ".jpeg", ".png", ".webp", ".json":
						typed = strings.TrimSuffix(typed, filepath.Ext(typed))
					}
				}
				typed = jobID + "-" + typed
			}
			args = append(args, flag, typed)
		case bool:
			args = append(args, flag+"="+strconv.FormatBool(typed))
		case json.Number:
			args = append(args, flag, typed.String())
		default:
			return nil, fmt.Errorf("option %q must be a string, number, boolean, or null", key)
		}
	}
	return args, nil
}

func isTextCapability(raw json.RawMessage) bool {
	var capability string
	_ = json.Unmarshal(raw, &capability)
	return capability == "generate_text" || capability == "analyze_text" || capability == "read_image"
}

func inferenceJobDefinition(options map[string]json.RawMessage) (plannerTool, error) {
	capability := "generate_image"
	if raw := options["capability"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &capability); err != nil || strings.TrimSpace(capability) == "" {
			return plannerTool{}, errors.New("inference capability must be a string")
		}
	}
	definitions, err := loadPlannerTools("evuinference")
	if err != nil {
		return plannerTool{}, err
	}
	for _, definition := range definitions {
		if definition.Name == capability {
			return definition, nil
		}
	}
	return plannerTool{}, fmt.Errorf("inference capability %q is disabled or unavailable", capability)
}

func isUploadOption(name string) bool {
	switch name {
	case "file", "logo", "compare_file", "foreground", "headlines_file", "content_file", "profile_lut":
		return true
	default:
		return false
	}
}

func (s *jobService) routeJob(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 3 || parts[0] != "v1" || parts[1] != "jobs" || parts[2] == "" {
		writeAPIError(w, http.StatusNotFound, "not_found", "route not found")
		return
	}
	job := s.getJob(parts[2])
	if job == nil {
		writeAPIError(w, http.StatusNotFound, "job_not_found", "job does not exist or has expired")
		return
	}
	principal := requestPrincipal(r.Context())
	if principal != "admin" && principal != job.ownerTokenID {
		writeAPIError(w, http.StatusNotFound, "job_not_found", "job does not exist or has expired")
		return
	}
	if len(parts) == 3 {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, job.snapshot())
		case http.MethodDelete:
			state, requested := job.requestCancel()
			if !requested {
				writeAPIError(w, http.StatusConflict, "job_finished", "job is already terminal: "+state)
				return
			}
			writeJSON(w, http.StatusAccepted, job.snapshot())
		default:
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET or DELETE")
		}
		return
	}
	if len(parts) == 5 && parts[3] == "files" {
		if r.Method != http.MethodGet {
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
			return
		}
		name, err := url.PathUnescape(parts[4])
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_filename", "file name is invalid")
			return
		}
		s.writeJobFile(w, r, job, name)
		return
	}
	if len(parts) != 4 {
		writeAPIError(w, http.StatusNotFound, "not_found", "route not found")
		return
	}
	switch parts[3] {
	case "events":
		if r.Method != http.MethodGet {
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
			return
		}
		s.streamEvents(w, r, job)
	case "result":
		if r.Method != http.MethodGet {
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
			return
		}
		s.writeJobResponse(w, r, job)
	case "response":
		if r.Method != http.MethodGet {
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
			return
		}
		s.writeJobResponse(w, r, job)
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "route not found")
	}
}

func (s *jobService) getJob(id string) *serverJob {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.jobs[id]
}

func (s *jobService) streamEvents(w http.ResponseWriter, r *http.Request, job *serverJob) {
	after := int64(0)
	if value := r.URL.Query().Get("after"); value != "" {
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil || parsed < 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid_event_id", "after must be a non-negative event id")
			return
		}
		after = parsed
	}
	connection, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer connection.Close(websocket.StatusNormalClosure, "")
	replay, events, unsubscribe := job.subscribe(after)
	defer unsubscribe()
	ctx := r.Context()
	lastID := after
	for _, event := range replay {
		if err := writeWebSocketEvent(ctx, connection, event); err != nil {
			return
		}
		lastID = event.ID
	}
	readErrors := make(chan error, 1)
	go func() {
		for {
			_, _, readErr := connection.Read(ctx)
			if readErr != nil {
				readErrors <- readErr
				return
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-readErrors:
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			if event.ID <= lastID {
				continue
			}
			if err := writeWebSocketEvent(ctx, connection, event); err != nil {
				return
			}
			lastID = event.ID
		case <-time.After(30 * time.Second):
			if err := connection.Ping(ctx); err != nil {
				return
			}
		}
	}
}

func writeWebSocketEvent(ctx context.Context, connection *websocket.Conn, event jobEvent) error {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return connection.Write(writeCtx, websocket.MessageText, data)
}

func (s *jobService) writeJobResponse(w http.ResponseWriter, r *http.Request, job *serverJob) {
	view := job.snapshot()
	if view.State != "succeeded" {
		writeAPIError(w, http.StatusConflict, "result_not_ready", "job has not completed successfully")
		return
	}
	response, ok := job.takeResponse(time.Now())
	if !ok {
		writeAPIError(w, http.StatusGone, "response_expired", "job response was already retrieved or expired")
		return
	}
	baseURL := requestBaseURL(r)
	for index := range response.Files {
		if strings.HasPrefix(response.Files[index].URL, "/") {
			response.Files[index].URL = baseURL + response.Files[index].URL
		}
	}
	if !response.inlineText {
		response.RawData = map[string]any{"files": response.Files}
		response.Answer = readableFileAnswer(response.Files)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *jobService) writeJobFile(w http.ResponseWriter, r *http.Request, job *serverJob, name string) {
	view := job.snapshot()
	if view.State != "succeeded" {
		writeAPIError(w, http.StatusConflict, "result_not_ready", "job has not completed successfully")
		return
	}
	if filepath.Base(name) != name || name == "." || name == ".." {
		writeAPIError(w, http.StatusBadRequest, "invalid_filename", "file name is invalid")
		return
	}
	allowed := false
	for _, resultName := range view.ResultFiles {
		if resultName == name {
			allowed = true
			break
		}
	}
	if !allowed {
		writeAPIError(w, http.StatusNotFound, "result_file_not_found", "job did not produce that file")
		return
	}
	if publicURL := view.ResultURLs[name]; publicURL != "" {
		http.Redirect(w, r, publicURL, http.StatusFound)
		return
	}
	file, err := os.Open(filepath.Join(s.outputDir, name))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "result_file_not_found", "job result file is unavailable")
		return
	}
	defer file.Close()
	if contentType := mime.TypeByExtension(filepath.Ext(name)); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
	info, err := file.Stat()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "result_file_error", "could not read job result file")
		return
	}
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func buildJobResponse(job *serverJob, outputDir string) (jobResponse, error) {
	view := job.snapshot()
	response := jobResponse{JobID: job.id, Files: make([]jobResponseFile, 0, len(view.ResultFiles))}
	textOutputs := make(map[string]string)
	for _, name := range view.ResultFiles {
		if filepath.Base(name) != name {
			return jobResponse{}, fmt.Errorf("invalid generated filename %q", name)
		}
		path := filepath.Join(outputDir, name)
		info, err := os.Stat(path)
		if err != nil {
			return jobResponse{}, fmt.Errorf("stat %s: %w", name, err)
		}
		mediaType := mime.TypeByExtension(filepath.Ext(name))
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		fileURL := view.ResultURLs[name]
		if fileURL == "" {
			fileURL = fmt.Sprintf("/v1/jobs/%s/files/%s", url.PathEscape(job.id), url.PathEscape(name))
		}
		response.Files = append(response.Files, jobResponseFile{Name: name, URL: fileURL, MediaType: mediaType, Size: info.Size()})
		switch strings.ToLower(filepath.Ext(name)) {
		case ".txt", ".json", ".md", ".csv":
			if info.Size() > maxInlineResponseBytes {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return jobResponse{}, fmt.Errorf("read %s: %w", name, err)
			}
			textOutputs[name] = string(data)
		}
	}
	if len(textOutputs) == 1 {
		response.inlineText = true
		for _, text := range textOutputs {
			response.RawData = parseRawOutput(text)
			response.Answer = humanReadableOutput(response.RawData, text)
		}
	} else if len(textOutputs) > 1 {
		response.inlineText = true
		allText := make(map[string]any, len(textOutputs))
		for name, text := range textOutputs {
			allText[name] = parseRawOutput(text)
		}
		response.RawData = allText
		response.Answer = humanReadableOutput(response.RawData, "")
	} else {
		response.RawData = map[string]any{"files": response.Files}
		response.Answer = readableFileAnswer(response.Files)
	}
	return response, nil
}

func parseRawOutput(text string) any {
	var value any
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err == nil {
		return value
	}
	return strings.TrimSpace(text)
}

func humanReadableOutput(raw any, fallback string) string {
	if object, ok := raw.(map[string]any); ok {
		if answer, ok := object["answer"].(string); ok && strings.TrimSpace(answer) != "" {
			return strings.TrimSpace(answer)
		}
		if data, ok := object["data"]; ok {
			if rendered, err := json.MarshalIndent(data, "", "  "); err == nil {
				return string(rendered)
			}
		}
	}
	if text, ok := raw.(string); ok && strings.TrimSpace(text) != "" {
		return strings.TrimSpace(text)
	}
	if strings.TrimSpace(fallback) != "" {
		return strings.TrimSpace(fallback)
	}
	if rendered, err := json.MarshalIndent(raw, "", "  "); err == nil {
		return string(rendered)
	}
	return "Job completed successfully."
}

func readableFileAnswer(files []jobResponseFile) string {
	if len(files) == 0 {
		return "Job completed successfully."
	}
	var lines []string
	if len(files) == 1 {
		lines = append(lines, "Job completed successfully. Generated file:")
	} else {
		lines = append(lines, fmt.Sprintf("Job completed successfully. Generated %d files:", len(files)))
	}
	for _, file := range files {
		lines = append(lines, fmt.Sprintf("- [%s](%s)", file.Name, file.URL))
	}
	return strings.Join(lines, "\n")
}

func requestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	forwarded := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]))
	if forwarded == "http" || forwarded == "https" {
		scheme = forwarded
	}
	if r.Host == "" {
		return ""
	}
	return scheme + "://" + r.Host
}

func (s *jobService) worker() {
	for {
		select {
		case <-s.rootCtx.Done():
			return
		case job := <-s.queue:
			if !job.begin() {
				continue
			}
			s.runJob(job)
		}
	}
}

func (s *jobService) runJob(job *serverJob) {
	before := outputFileSet(s.outputDir)
	stdout := jobEventWriter{job: job, eventType: "log"}
	stderr := jobEventWriter{job: job, eventType: "log"}
	var err error
	// Google Ads prints its report instead of writing a file, so keep a copy.
	var report bytes.Buffer
	if job.module == workflowModuleName {
		err = s.runWorkflowJob(job, stdout, stderr)
	} else {
		tool := s.tools[job.module]
		contextTool, ok := tool.(ContextTool)
		if !ok {
			job.setError("module does not support context-aware execution")
			job.setState("failed", "Module execution is unavailable")
			return
		}
		args, readErr := s.readJobArgs(job)
		if readErr != nil {
			job.setError(readErr.Error())
			job.setState("failed", readErr.Error())
			return
		}
		jobContext := context.WithValue(job.ctx, serverJobExecutionKey{}, true)
		if job.credentials != nil {
			jobContext = job.credentials.attach(jobContext)
			job.credentials = nil
		}
		if job.module == "evuinference" {
			jobContext = context.WithValue(jobContext, inferenceUsageHookKey{}, func(task string, inputTokens, outputTokens int64) {
				s.statsMu.Lock()
				defer s.statsMu.Unlock()
				stats := &s.statsForPrincipalLocked(job.ownerTokenID).HuggingFace
				if isTextTask(task) {
					stats.TextGenerationRequests++
					stats.InputTokens += inputTokens
					stats.OutputTokens += outputTokens
				} else {
					stats.ImageInferenceRequests++
				}
			})
		}
		var moduleStdout io.Writer = stdout
		if job.module == "evumarketing" {
			moduleStdout = io.MultiWriter(stdout, &report)
		}
		err = contextTool.RunContext(jobContext, args, moduleStdout, stderr)
	}
	created := newOutputFiles(s.outputDir, before)
	if job.ctx.Err() != nil {
		removeOutputFiles(s.outputDir, created)
		job.setError("job canceled")
		job.setState("canceled", "Job canceled")
		return
	}
	if err != nil {
		removeOutputFiles(s.outputDir, created)
		job.setError(err.Error())
		job.setState("failed", err.Error())
		return
	}
	if len(created) == 0 && report.Len() > 0 {
		name, writeErr := saveJobReport(s.outputDir, job.id, report.Bytes())
		if writeErr != nil {
			job.setError("save module report: " + writeErr.Error())
			job.setState("failed", "Could not save the report")
			return
		}
		created = []string{name}
	}
	if len(created) == 0 {
		job.setError("module completed without producing a result file")
		job.setState("failed", job.snapshot().Error)
		return
	}
	if s.options.bunny != nil {
		urls, uploadErr := uploadJobImages(job.ctx, s.options.bunny, s.outputDir, job.id, created)
		if uploadErr != nil {
			removeOutputFiles(s.outputDir, created)
			job.setError("upload generated images to Bunny: " + uploadErr.Error())
			job.setState("failed", "Image upload failed")
			return
		}
		job.setResultURLs(urls)
		for name, publicURL := range urls {
			job.publish("image_url", name+" "+publicURL)
		}
	}
	job.setResults(created)
	response, responseErr := buildJobResponse(job, s.outputDir)
	if responseErr != nil {
		job.setError("prepare JSON job response: " + responseErr.Error())
		job.setState("failed", "Could not prepare JSON response")
		return
	}
	job.setResponse(response, time.Now().Add(jobResponseRetention))
	job.setState("succeeded", "Job completed")
}

func (s *jobService) readJobArgs(job *serverJob) ([]string, error) {
	optionsPath := filepath.Join(job.workspace, "options.json")
	data, err := os.ReadFile(optionsPath)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Args []string `json:"args"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	return payload.Args, nil
}

// saveJobReport writes a module's printed result as the job's result file:
// .json when it is valid JSON, otherwise .txt.
func saveJobReport(dir, jobID string, data []byte) (string, error) {
	ext := ".txt"
	if json.Valid(bytes.TrimSpace(data)) {
		ext = ".json"
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	name := "google-ads-" + jobID + ext
	return name, os.WriteFile(filepath.Join(dir, name), data, 0600)
}

type jobEventWriter struct {
	job       *serverJob
	eventType string
}

func (w jobEventWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	message := strings.TrimSpace(string(p))
	if len(message) > 4096 {
		message = message[:4096]
	}
	if message != "" {
		w.job.publish(w.eventType, message)
	}
	return len(p), nil
}

func (s *jobService) cleanupLoop() {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-s.rootCtx.Done():
			return
		case now := <-ticker.C:
			s.mu.Lock()
			for id, job := range s.jobs {
				view := job.snapshot()
				if view.FinishedAt == nil || now.Sub(*view.FinishedAt) < jobRetention {
					continue
				}
				for _, name := range view.ResultFiles {
					_ = os.Remove(filepath.Join(s.outputDir, name))
				}
				_ = os.RemoveAll(job.workspace)
				delete(s.jobs, id)
			}
			s.mu.Unlock()
		}
	}
}

func outputFileSet(dir string) map[string]bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return map[string]bool{}
	}
	result := make(map[string]bool, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err == nil && info.Mode().IsRegular() {
			result[entry.Name()] = true
		}
	}
	return result
}

func newOutputFiles(dir string, before map[string]bool) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if before[entry.Name()] {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.Mode().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names
}

func removeOutputFiles(dir string, names []string) {
	for _, name := range names {
		if filepath.Base(name) == name {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

func dependencyStatus() map[string]bool {
	_, ffmpeg := lookupPath("ffmpeg")
	_, ffprobe := lookupPath("ffprobe")
	_, magick := lookupPath("magick")
	if !magick {
		_, magick = lookupPath("convert")
	}
	_, rembgErr := findRembg()
	return map[string]bool{"ffmpeg": ffmpeg, "ffprobe": ffprobe, "imagemagick": magick, "rembg": rembgErr == nil}
}

func lookupPath(name string) (string, bool) {
	path, err := exec.LookPath(name)
	return path, err == nil
}

func newJobID() (string, error) {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(data[:]), nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}
