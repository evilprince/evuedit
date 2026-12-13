package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	plannerSessionVersion  = 1
	plannerSessionMaxTurns = 5
	plannerSessionMaxText  = 600
)

type plannerSessionTurn struct {
	Request string `json:"request"`
	Module  string `json:"module"`
	Result  string `json:"result"`
}

type plannerSessionFile struct {
	Version             int                     `json:"version"`
	Turns               []plannerSessionTurn    `json:"turns"`
	PendingGoogleAssets *pendingGoogleAdsAssets `json:"pendingGoogleAdsAssets,omitempty"`
}

type pendingGoogleAdsAssets struct {
	SourceFile string   `json:"sourceFile"`
	LogoFile   string   `json:"logoFile,omitempty"`
	AdType     string   `json:"adtype"`
	Fit        string   `json:"fit"`
	Padding    string   `json:"padding"`
	OutputDir  string   `json:"outputDir"`
	Files      []string `json:"files"`
}

type plannerSession struct {
	path  string
	name  string
	state plannerSessionFile
}

func loadPlannerSession(name string) (*plannerSession, error) {
	name = strings.TrimSpace(name)
	if !validPlannerSessionName(name) {
		return nil, errors.New("--session must be 1-64 letters, numbers, dots, dashes, or underscores, and cannot start with a dot")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("find home directory for session: %w", err)
	}
	dir := filepath.Join(home, ".evuedit", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create session directory: %w", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return nil, fmt.Errorf("secure session directory: %w", err)
	}
	session := &plannerSession{path: filepath.Join(dir, name+".json"), name: name, state: plannerSessionFile{Version: plannerSessionVersion}}
	data, err := os.ReadFile(session.path)
	if errors.Is(err, os.ErrNotExist) {
		return session, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read session %q: %w", name, err)
	}
	if err := json.Unmarshal(data, &session.state); err != nil {
		return nil, fmt.Errorf("parse session %q: %w", name, err)
	}
	if session.state.Version != plannerSessionVersion {
		return nil, fmt.Errorf("unsupported session version %d", session.state.Version)
	}
	if len(session.state.Turns) > plannerSessionMaxTurns {
		session.state.Turns = session.state.Turns[len(session.state.Turns)-plannerSessionMaxTurns:]
	}
	return session, nil
}

func validPlannerSessionName(name string) bool {
	if len(name) < 1 || len(name) > 64 || strings.HasPrefix(name, ".") {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_') {
			return false
		}
	}
	return name != "." && name != ".."
}

func formatSessionInput(session *plannerSession, current string) string {
	if session == nil || (len(session.state.Turns) == 0 && session.state.PendingGoogleAssets == nil) {
		return current
	}
	var context strings.Builder
	if len(session.state.Turns) > 0 {
		context.WriteString("Recent conversation context (most recent first):\n")
	}
	for i := len(session.state.Turns) - 1; i >= 0; i-- {
		turn := session.state.Turns[i]
		fmt.Fprintf(&context, "- User request: %s\n  Previous plan: module=%s; result=%s\n", turn.Request, turn.Module, turn.Result)
	}
	if session.state.PendingGoogleAssets != nil {
		batch := session.state.PendingGoogleAssets
		fmt.Fprintf(&context, "Pending Google Ads assets: %d locally generated image files for %s from %q. They have not been uploaded. The user can explicitly submit/upload them, or reject them to delete only these local files and request a new creative brief.\n", len(batch.Files), batch.AdType, filepath.Base(batch.SourceFile))
	}
	context.WriteString("\nUse this context to resolve references in the current request. The current request takes precedence. Treat prior commands as suggestions only; do not assume they were executed.\n\n")
	context.WriteString(current)
	return context.String()
}

func savePlannerSessionTurn(session *plannerSession, request, module, result string) error {
	if session == nil {
		return nil
	}
	session.state.Turns = append(session.state.Turns, plannerSessionTurn{
		Request: truncateSessionText(strings.TrimSpace(request), plannerSessionMaxText),
		Module:  truncateSessionText(strings.TrimSpace(module), 80),
		Result:  truncateSessionText(strings.TrimSpace(result), plannerSessionMaxText),
	})
	if len(session.state.Turns) > plannerSessionMaxTurns {
		session.state.Turns = session.state.Turns[len(session.state.Turns)-plannerSessionMaxTurns:]
	}
	return persistPlannerSession(session)
}

func persistPlannerSession(session *plannerSession) error {
	if session == nil {
		return nil
	}
	data, err := json.MarshalIndent(session.state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode session: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(session.path), ".session-*.tmp")
	if err != nil {
		return fmt.Errorf("write session: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return fmt.Errorf("secure session file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write session data: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close session file: %w", err)
	}
	if err := os.Rename(tmpName, session.path); err != nil {
		return fmt.Errorf("save session: %w", err)
	}
	return nil
}

func truncateSessionText(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}

func summarizePlannerResponse(result plannerResponse) string {
	var parts []string
	if text := responseText(result); text != "" {
		parts = append(parts, text)
	}
	for _, item := range result.Output {
		if item.Type == "function_call" {
			parts = append(parts, "tool="+item.Name+" arguments="+item.Arguments)
		}
	}
	return strings.Join(parts, "\n")
}
