package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

type toolApprovalGrantedKey struct{}

type approvalRequest struct {
	ID         string    `json:"id"`
	RunID      string    `json:"run_id,omitempty"`
	Tool       string    `json:"tool"`
	Arguments  string    `json:"arguments"`
	Risk       string    `json:"risk"`
	Permission string    `json:"permission"`
	CreatedAt  time.Time `json:"created_at"`
	decision   chan bool
}

var (
	approvalMu sync.Mutex
	pendingApprovals = map[string]*approvalRequest{}
	approvalCounter uint64
)

func requestToolApproval(ctx context.Context, tool registeredAgentTool, name, args string) error {
	if len(args) > 16*1024 {
		return errors.New("аргументы для подтверждения превышают допустимый размер")
	}
	approvalMu.Lock()
	approvalCounter++
	id := fmt.Sprintf("approval-%d-%d", time.Now().UnixNano(), approvalCounter)
	request := &approvalRequest{
		ID: id, Tool: name, Arguments: args, Risk: tool.risk,
		Permission: tool.permission, CreatedAt: time.Now().UTC(),
		decision: make(chan bool, 1),
	}
	if runID, ok := ctx.Value(auditRunIDKey{}).(string); ok {
		request.RunID = runID
	}
	pendingApprovals[id] = request
	approvalMu.Unlock()

	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	defer func() {
		approvalMu.Lock()
		delete(pendingApprovals, id)
		approvalMu.Unlock()
	}()

	select {
	case approved := <-request.decision:
		if !approved {
			return errors.New("пользователь отклонил действие")
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("время ожидания подтверждения истекло")
	}
}

func listPendingApprovals() []approvalRequest {
	approvalMu.Lock()
	defer approvalMu.Unlock()
	result := make([]approvalRequest, 0, len(pendingApprovals))
	for _, request := range pendingApprovals {
		copy := *request
		copy.decision = nil
		result = append(result, copy)
	}
	return result
}

func decideToolApproval(id string, approved bool) error {
	approvalMu.Lock()
	request := pendingApprovals[id]
	if request == nil {
		approvalMu.Unlock()
		return errors.New("запрос подтверждения не найден или уже завершён")
	}
	select {
	case request.decision <- approved:
		approvalMu.Unlock()
		return nil
	default:
		approvalMu.Unlock()
		return errors.New("решение для этого запроса уже отправлено")
	}
}
