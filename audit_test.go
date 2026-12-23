package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuditLogRecordsMetadataWithoutArgumentsOrContent(t *testing.T) {
	oldPath := auditPath
	oldEvents := auditEvents
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	auditMu.Lock()
	auditPath = path
	auditEvents = nil
	auditMu.Unlock()
	defer func() {
		auditMu.Lock()
		auditPath = oldPath
		auditEvents = oldEvents
		auditMu.Unlock()
	}()

	ctx := context.WithValue(context.Background(), auditRunIDKey{}, "run-test-123")
	tool := registeredAgentTool{risk: "L0", permission: "filesystem.content.read"}
	recordToolAudit(ctx, tool, "read_text_file", "success", time.Now().Add(-15*time.Millisecond), false)

	data, err := os.ReadFile(path)
	if err != nil { t.Fatalf("read audit file: %v", err) }
	text := string(data)
	for _, expected := range []string{"read_text_file", "filesystem.content.read", "success", "run-test-123"} {
		if !strings.Contains(text, expected) { t.Errorf("audit record missing %q: %s", expected, text) }
	}
	for _, forbidden := range []string{"PRIVATE_CONTENT", "api-secret", "arguments"} {
		if strings.Contains(text, forbidden) { t.Errorf("audit log unexpectedly contains %q", forbidden) }
	}
	events := recentAuditEvents(10)
	if len(events) != 1 || events[0].Tool != "read_text_file" || events[0].Failed {
		t.Fatalf("unexpected in-memory audit events: %#v", events)
	}
}

func TestAuditLogCapsRequestedHistory(t *testing.T) {
	oldEvents := auditEvents
	auditMu.Lock()
	auditEvents = nil
	for i := 0; i < 250; i++ {
		auditEvents = append(auditEvents, AuditEvent{Tool: "calculator", Status: "success"})
	}
	auditMu.Unlock()
	defer func() { auditMu.Lock(); auditEvents = oldEvents; auditMu.Unlock() }()
	if got := len(recentAuditEvents(100)); got != 100 {
		t.Fatalf("expected 100 events, got %d", got)
	}
	if got := len(recentAuditEvents(999)); got != 100 {
		t.Fatalf("invalid limit should default to 100, got %d", got)
	}
}
