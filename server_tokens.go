package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const maxTokenRequestBytes = 16 * 1024

type issuedToken struct {
	ID                  string     `json:"id"`
	Name                string     `json:"name"`
	Hash                string     `json:"hash"`
	InferenceDailyLimit int        `json:"inferenceDailyLimit"`
	CreatedAt           time.Time  `json:"createdAt"`
	ExpiresAt           time.Time  `json:"expiresAt"`
	RevokedAt           *time.Time `json:"revokedAt,omitempty"`
}

type issuedTokenView struct {
	ID                  string     `json:"id"`
	Name                string     `json:"name"`
	InferenceDailyLimit int        `json:"inferenceDailyLimit"`
	CreatedAt           time.Time  `json:"createdAt"`
	ExpiresAt           time.Time  `json:"expiresAt"`
	RevokedAt           *time.Time `json:"revokedAt,omitempty"`
	Token               string     `json:"token,omitempty"`
}

type createTokenRequest struct {
	Name                string    `json:"name"`
	ExpiresIn           int64     `json:"expiresIn,omitempty"`
	ExpiresAt           time.Time `json:"expiresAt,omitempty"`
	InferenceDailyLimit int       `json:"inferenceDailyLimit,omitempty"`
}

type updateTokenRequest struct {
	InferenceDailyLimit int `json:"inferenceDailyLimit"`
}

func tokenHash(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func generateClientToken() (string, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}
	return "evu_" + base64.RawURLEncoding.EncodeToString(secret), nil
}

func (s *jobService) tokenStorePath() string {
	return filepath.Join(s.options.dataDir, ".evuedit", "tokens.json")
}

func (s *jobService) loadIssuedTokens() error {
	path := s.tokenStorePath()
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("token store must be a regular file")
	}
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var records []issuedToken
	if err := json.Unmarshal(data, &records); err != nil {
		return fmt.Errorf("decode token store: %w", err)
	}
	for _, record := range records {
		if record.ID == "" || len(record.Hash) != 64 || record.ExpiresAt.IsZero() {
			return errors.New("token store contains an invalid record")
		}
		if record.InferenceDailyLimit < 100 {
			record.InferenceDailyLimit = s.inferenceDailyLimit
		}
		s.issuedTokens[record.ID] = record
	}
	return nil
}

func (s *jobService) persistIssuedTokensLocked() error {
	dir := filepath.Dir(s.tokenStorePath())
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return err
	}
	records := make([]issuedToken, 0, len(s.issuedTokens))
	for _, record := range s.issuedTokens {
		records = append(records, record)
	}
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tokens-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.tokenStorePath())
}

type authPrincipalContextKey struct{}

func requestPrincipal(ctx context.Context) string {
	principal, _ := ctx.Value(authPrincipalContextKey{}).(string)
	return principal
}

func scopedPlannerSession(principal, session string) string {
	if principal == "" || principal == "admin" {
		return session
	}
	hash := sha256.Sum256([]byte(principal + ":" + session))
	return "u" + hex.EncodeToString(hash[:24])
}

func (s *jobService) adminTokens(w http.ResponseWriter, r *http.Request) {
	if !s.adminAuthorized(r) {
		writeAPIError(w, http.StatusForbidden, "admin_required", "server admin token required")
		return
	}
	if s.tokenStoreErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "token_store_error", "token storage is unavailable")
		return
	}
	if r.URL.Path == "/v1/admin/tokens" {
		switch r.Method {
		case http.MethodGet:
			s.listIssuedTokens(w)
		case http.MethodPost:
			s.createIssuedToken(w, r)
		default:
			w.Header().Set("Allow", "GET, POST")
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET or POST")
		}
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) == 5 && parts[0] == "v1" && parts[1] == "admin" && parts[2] == "tokens" && parts[3] != "" && parts[4] == "stats" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
			return
		}
		s.tokenMu.RLock()
		_, exists := s.issuedTokens[parts[3]]
		s.tokenMu.RUnlock()
		if !exists {
			writeAPIError(w, http.StatusNotFound, "token_not_found", "token does not exist")
			return
		}
		s.writeTokenStats(w, parts[3])
		return
	}
	if len(parts) != 4 || parts[0] != "v1" || parts[1] != "admin" || parts[2] != "tokens" || parts[3] == "" {
		writeAPIError(w, http.StatusNotFound, "not_found", "route not found")
		return
	}
	if r.Method == http.MethodPatch {
		s.updateIssuedToken(w, r, parts[3])
		return
	}
	if r.Method != http.MethodDelete {
		w.Header().Set("Allow", "DELETE, PATCH")
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use DELETE or PATCH")
		return
	}
	s.revokeIssuedToken(w, parts[3])
}

func (s *jobService) listIssuedTokens(w http.ResponseWriter) {
	s.tokenMu.RLock()
	defer s.tokenMu.RUnlock()
	views := make([]issuedTokenView, 0, len(s.issuedTokens))
	for _, record := range s.issuedTokens {
		views = append(views, tokenView(record, ""))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].CreatedAt.Before(views[j].CreatedAt) })
	writeJSON(w, http.StatusOK, map[string]any{"tokens": views})
}

func (s *jobService) createIssuedToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxTokenRequestBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request createTokenRequest
	if err := decoder.Decode(&request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_token_request", "provide a valid JSON body with name and expiry")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeAPIError(w, http.StatusBadRequest, "invalid_token_request", "request body must contain one JSON object")
		return
	}
	request.Name = strings.TrimSpace(request.Name)
	if request.Name == "" || len(request.Name) > 120 {
		writeAPIError(w, http.StatusBadRequest, "invalid_token_name", "name must contain between 1 and 120 characters")
		return
	}
	if (request.ExpiresIn > 0) == !request.ExpiresAt.IsZero() {
		writeAPIError(w, http.StatusBadRequest, "invalid_token_expiry", "provide exactly one of expiresIn (seconds) or expiresAt (RFC3339)")
		return
	}
	now := time.Now().UTC()
	expiresAt := request.ExpiresAt.UTC()
	if request.ExpiresIn > 0 {
		if request.ExpiresIn < 60 || request.ExpiresIn > int64((10*365*24*time.Hour)/time.Second) {
			writeAPIError(w, http.StatusBadRequest, "invalid_token_expiry", "expiresIn must be between 60 seconds and 10 years")
			return
		}
		expiresAt = now.Add(time.Duration(request.ExpiresIn) * time.Second)
	}
	if !expiresAt.After(now) {
		writeAPIError(w, http.StatusBadRequest, "invalid_token_expiry", "expiresAt must be in the future")
		return
	}
	if expiresAt.After(now.Add(10 * 365 * 24 * time.Hour)) {
		writeAPIError(w, http.StatusBadRequest, "invalid_token_expiry", "token expiry cannot be more than 10 years away")
		return
	}
	token, err := generateClientToken()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "token_generation_error", "could not generate client token")
		return
	}
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "token_generation_error", "could not generate client token id")
		return
	}
	record := issuedToken{
		ID: hex.EncodeToString(idBytes), Name: request.Name, Hash: tokenHash(token),
		InferenceDailyLimit: request.InferenceDailyLimit,
		CreatedAt:           now, ExpiresAt: expiresAt,
	}
	if record.InferenceDailyLimit == 0 {
		record.InferenceDailyLimit = s.inferenceDailyLimit
	}
	if record.InferenceDailyLimit < 100 || record.InferenceDailyLimit > 1_000_000 {
		writeAPIError(w, http.StatusBadRequest, "invalid_inference_limit", "inferenceDailyLimit must be between 100 and 1000000")
		return
	}
	s.tokenMu.Lock()
	s.issuedTokens[record.ID] = record
	err = s.persistIssuedTokensLocked()
	if err != nil {
		delete(s.issuedTokens, record.ID)
	}
	s.tokenMu.Unlock()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "token_store_error", "could not save client token")
		return
	}
	writeJSON(w, http.StatusCreated, tokenView(record, token))
}

func (s *jobService) updateIssuedToken(w http.ResponseWriter, r *http.Request, id string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxTokenRequestBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request updateTokenRequest
	if err := decoder.Decode(&request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_token_request", "provide inferenceDailyLimit as a JSON integer")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeAPIError(w, http.StatusBadRequest, "invalid_token_request", "request body must contain one JSON object")
		return
	}
	if request.InferenceDailyLimit < 100 || request.InferenceDailyLimit > 1_000_000 {
		writeAPIError(w, http.StatusBadRequest, "invalid_inference_limit", "inferenceDailyLimit must be between 100 and 1000000")
		return
	}
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	record, exists := s.issuedTokens[id]
	if !exists {
		writeAPIError(w, http.StatusNotFound, "token_not_found", "token does not exist")
		return
	}
	previous := record
	record.InferenceDailyLimit = request.InferenceDailyLimit
	s.issuedTokens[id] = record
	if err := s.persistIssuedTokensLocked(); err != nil {
		s.issuedTokens[id] = previous
		writeAPIError(w, http.StatusInternalServerError, "token_store_error", "could not update client token")
		return
	}
	writeJSON(w, http.StatusOK, tokenView(record, ""))
}

func (s *jobService) revokeIssuedToken(w http.ResponseWriter, id string) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	record, exists := s.issuedTokens[id]
	if !exists {
		writeAPIError(w, http.StatusNotFound, "token_not_found", "token does not exist")
		return
	}
	if record.RevokedAt == nil {
		now := time.Now().UTC()
		record.RevokedAt = &now
		s.issuedTokens[id] = record
		if err := s.persistIssuedTokensLocked(); err != nil {
			record.RevokedAt = nil
			s.issuedTokens[id] = record
			writeAPIError(w, http.StatusInternalServerError, "token_store_error", "could not revoke client token")
			return
		}
	}
	writeJSON(w, http.StatusOK, tokenView(record, ""))
}

func tokenView(record issuedToken, token string) issuedTokenView {
	return issuedTokenView{
		ID: record.ID, Name: record.Name, InferenceDailyLimit: record.InferenceDailyLimit, CreatedAt: record.CreatedAt,
		ExpiresAt: record.ExpiresAt, RevokedAt: record.RevokedAt, Token: token,
	}
}
