package main

import (
 "context"
 "strings"
 "testing"
)

func TestClickMouseRejectsUnsupportedButtonBeforeDesktopCall(t *testing.T) {
 _, err := executeClickMouse(context.Background(), `{"x":10,"y":10,"button":"middle"}`)
 if err == nil || !strings.Contains(err.Error(), "left и right") { t.Fatalf("expected unsupported button error, got %v", err) }
}

func TestTypeTextRejectsControlCharacters(t *testing.T) {
 _, err := executeTypeText(context.Background(), `{"text":"hello\nworld"}`)
 if err == nil || !strings.Contains(err.Error(), "управляющие символы") { t.Fatalf("expected control character error, got %v", err) }
}

func TestTypeTextRejectsMoreThan500Characters(t *testing.T) {
 value := strings.Repeat("a", 501)
 raw := `{"text":"` + value + `"}`
 _, err := executeTypeText(context.Background(), raw)
 if err == nil { t.Fatal("expected text length error") }
}
