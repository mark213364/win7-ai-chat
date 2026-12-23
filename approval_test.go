package main

import (
	"context"
	"testing"
	"time"
)

func TestApprovalBrokerRequiresExplicitDecision(t *testing.T) {
	tool := registeredAgentTool{risk: "L1", permission: "filesystem.write"}
	result := make(chan error, 1)
	go func() {
		result <- requestToolApproval(context.Background(), tool, "write_file", `{"path":"C:\\Temp\\note.txt"}`)
	}()

	var pending []approvalRequest
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		pending = listPendingApprovals()
		if len(pending) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(pending) != 1 {
		t.Fatalf("expected one pending approval, got %d", len(pending))
	}
	if pending[0].Tool != "write_file" || pending[0].Risk != "L1" {
		t.Fatalf("unexpected approval details: %#v", pending[0])
	}
	select {
	case err := <-result:
		t.Fatalf("approval returned before user decision: %v", err)
	default:
	}
	if err := decideToolApproval(pending[0].ID, true); err != nil {
		t.Fatalf("decision failed: %v", err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("approved action should continue: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("approval waiter did not resume")
	}
	if err := decideToolApproval(pending[0].ID, true); err == nil {
		t.Fatal("a completed approval must not be reusable")
	}
}

func TestApprovalBrokerRejectsAction(t *testing.T) {
	tool := registeredAgentTool{risk: "L2", permission: "process.terminate"}
	result := make(chan error, 1)
	go func() {
		result <- requestToolApproval(context.Background(), tool, "terminate_process", `{"pid":123}`)
	}()
	deadline := time.Now().Add(time.Second)
	var pending []approvalRequest
	for time.Now().Before(deadline) {
		pending = listPendingApprovals()
		if len(pending) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(pending) != 1 {
		t.Fatalf("expected pending approval, got %d", len(pending))
	}
	if err := decideToolApproval(pending[0].ID, false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("rejected action must not continue")
		}
	case <-time.After(time.Second):
		t.Fatal("rejection waiter did not resume")
	}
}
