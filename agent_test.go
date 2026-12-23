package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCalculatorTool(t *testing.T) {
	value, err := executeAgentTool(context.Background(), "calculator", `{"operation":"add","a":2,"b":3}`)
	if err != nil {
		t.Fatalf("calculator returned error: %v", err)
	}
	result := value.(map[string]interface{})["result"]
	if result != float64(5) {
		t.Fatalf("expected 5, got %#v", result)
	}
}

func TestCalculatorRejectsInvalidArguments(t *testing.T) {
	cases := []string{
		`{"operation":"add","b":3}`,
		`{"operation":"add","a":2,"b":3,"extra":1}`,
		`{"operation":"divide","a":1,"b":0}`,
		`{"operation":"unknown","a":1,"b":2}`,
	}
	for _, input := range cases {
		if _, err := executeAgentTool(context.Background(), "calculator", input); err == nil {
			t.Errorf("expected invalid arguments to fail: %s", input)
		}
	}
}

func TestAgentToolCallingCycle(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		var request struct {
			Messages []AgentMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode provider request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if len(request.Messages) == 2 {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call-1","type":"function","function":{"name":"calculator","arguments":"{\"operation\":\"add\",\"a\":2,\"b\":3}"}}]}}]}`))
			return
		}
		if len(request.Messages) < 4 || request.Messages[len(request.Messages)-1].Role != "tool" {
			t.Errorf("tool result was not sent back to the model: %#v", request.Messages)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"5"}}]}`))
	}))
	defer server.Close()

	result, err := runAgent(context.Background(), Config{BaseURL: server.URL, APIKey: "test", Model: "test-model"}, []AgentMessage{{Role: "user", Content: "Сколько будет 2+3?"}}, 4)
	if err != nil {
		t.Fatalf("runAgent returned error: %v", err)
	}
	if result.Reply != "5" || result.ToolCalls != 1 || result.Steps != 2 {
		t.Fatalf("unexpected result: %#v", result)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected two model calls, got %d", calls)
	}
}

func TestAgentStopsAtStepLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call-1","type":"function","function":{"name":"get_current_time","arguments":"{}"}}]}}]}`))
	}))
	defer server.Close()

	_, err := runAgent(context.Background(), Config{BaseURL: server.URL, APIKey: "test", Model: "test-model"}, []AgentMessage{{Role: "user", Content: "time"}}, 1)
	if err == nil || !strings.Contains(err.Error(), "лимит шагов") {
		t.Fatalf("expected step limit error, got %v", err)
	}
}

func TestAgentHonorsCancellation(t *testing.T) {
	entered := make(chan struct{})
	releaseHandler := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-r.Context().Done():
		case <-releaseHandler:
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := runAgent(ctx, Config{BaseURL: server.URL, APIKey: "test", Model: "test-model"}, []AgentMessage{{Role: "user", Content: "hello"}}, 3)
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("provider request did not start")
	}
	cancel()
	// Always release the test handler: cancellation of the outbound request
	// does not guarantee that the server-side handler context is observed
	// before httptest.Server.Close waits for active connections.
	close(releaseHandler)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancellation error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("agent did not stop after cancellation")
	}
}
