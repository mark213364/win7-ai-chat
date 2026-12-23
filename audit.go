package main

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type auditRunIDKey struct{}

type AuditEvent struct {
	Time       string `json:"time"`
	RunID      string `json:"run_id,omitempty"`
	Tool       string `json:"tool"`
	Risk       string `json:"risk"`
	Permission string `json:"permission"`
	Status     string `json:"status"`
	DurationMS int64  `json:"duration_ms"`
	Failed     bool   `json:"failed"`
}

var (
	auditMu sync.Mutex
	auditPath string
	auditEvents []AuditEvent
	maxAuditEvents = 500
)

func recordToolAudit(ctx context.Context, tool registeredAgentTool, name, status string, started time.Time, failed bool) {
	event := AuditEvent{
		Time: time.Now().Format(time.RFC3339),
		Tool: name,
		Risk: tool.risk,
		Permission: tool.permission,
		Status: status,
		DurationMS: time.Since(started).Milliseconds(),
		Failed: failed,
	}
	if runID, ok := ctx.Value(auditRunIDKey{}).(string); ok {
		event.RunID = runID
	}

	auditMu.Lock()
	defer auditMu.Unlock()
	auditEvents = append(auditEvents, event)
	if len(auditEvents) > maxAuditEvents {
		auditEvents = append([]AuditEvent(nil), auditEvents[len(auditEvents)-maxAuditEvents:]...)
	}
	if auditPath == "" {
		return
	}
	if info, err := os.Stat(auditPath); err == nil && info.Size() > 2*1024*1024 {
		backup := auditPath + ".1"
		_ = os.Remove(backup)
		_ = os.Rename(auditPath, backup)
	}
	file, err := os.OpenFile(auditPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	_ = json.NewEncoder(file).Encode(event)
	_ = file.Close()
}

func recentAuditEvents(limit int) []AuditEvent {
	if limit < 1 || limit > 200 {
		limit = 100
	}
	auditMu.Lock()
	defer auditMu.Unlock()
	if len(auditEvents) > 0 {
		start := len(auditEvents) - limit
		if start < 0 { start = 0 }
		result := make([]AuditEvent, len(auditEvents)-start)
		copy(result, auditEvents[start:])
		return result
	}
	if auditPath == "" {
		return []AuditEvent{}
	}
	file, err := os.Open(auditPath)
	if err != nil {
		return []AuditEvent{}
	}
	defer file.Close()
	events := make([]AuditEvent, 0, limit)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 64*1024)
	for scanner.Scan() {
		var event AuditEvent
		if json.Unmarshal(scanner.Bytes(), &event) == nil {
			events = append(events, event)
			if len(events) > limit {
				events = events[1:]
			}
		}
	}
	return events
}

func initializeAuditPath(executableDir string) {
	auditMu.Lock()
	defer auditMu.Unlock()
	auditPath = filepath.Join(executableDir, "audit.jsonl")
	file, err := os.Open(auditPath)
	if err != nil { return }
	defer file.Close()
	loaded := make([]AuditEvent, 0, maxAuditEvents)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 64*1024)
	for scanner.Scan() {
		var event AuditEvent
		if json.Unmarshal(scanner.Bytes(), &event) == nil {
			loaded = append(loaded, event)
			if len(loaded) > maxAuditEvents {
				loaded = loaded[1:]
			}
		}
	}
	auditEvents = loaded
}
