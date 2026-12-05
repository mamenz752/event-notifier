package shared

import (
	"strings"
	"testing"
	"time"
)

func TestNewRecoveryLog_Key(t *testing.T) {
	receivedAt := time.Date(2026, 12, 6, 1, 2, 3, 0, time.UTC)

	log := NewRecoveryLog("router", "main-queue", "invalid_event", "msg-123", 2, receivedAt, []byte(`{"a":1}`))

	want := "logs/" + time.Now().UTC().Format("2006/01/02") + "/msg-123.json"
	if got := log.Key(); got != want {
		t.Errorf("Key() = %q, want %q", got, want)
	}
	if log.Worker != "router" {
		t.Errorf("Worker = %q, want %q", log.Worker, "router")
	}
	if log.Queue != "main-queue" {
		t.Errorf("Queue = %q, want %q", log.Queue, "main-queue")
	}
	if log.Reason != "invalid_event" {
		t.Errorf("Reason = %q, want %q", log.Reason, "invalid_event")
	}
	if log.MessageID != "msg-123" {
		t.Errorf("MessageID = %q, want %q", log.MessageID, "msg-123")
	}
	if log.Attempts != 2 {
		t.Errorf("Attempts = %d, want %d", log.Attempts, 2)
	}
	if !log.ReceivedAt.Equal(receivedAt) {
		t.Errorf("ReceivedAt = %v, want %v", log.ReceivedAt, receivedAt)
	}
	if log.Body != `{"a":1}` {
		t.Errorf("Body = %q, want %q", log.Body, `{"a":1}`)
	}
}

func TestNewRecoveryLog_KeyWithoutMessageID(t *testing.T) {
	log := NewRecoveryLog("router", "main-queue", "decode_failed", "", 1, time.Now(), nil)

	if !strings.HasPrefix(log.Key(), "logs/") {
		t.Errorf("Key() = %q, want prefix %q", log.Key(), "logs/")
	}
	if !strings.HasSuffix(log.Key(), ".json") {
		t.Errorf("Key() = %q, want suffix %q", log.Key(), ".json")
	}
}

func TestNewRecoveryLog_BodyTruncated(t *testing.T) {
	long := []byte(strings.Repeat("a", MaxRecoveryBodyBytes+100))

	log := NewRecoveryLog("router", "main-queue", "invalid_event", "msg-1", 1, time.Now(), long)

	if len(log.Body) > MaxRecoveryBodyBytes+len("...(truncated)") {
		t.Errorf("Body length = %d, want <= %d", len(log.Body), MaxRecoveryBodyBytes+len("...(truncated)"))
	}
	if !strings.HasSuffix(log.Body, "...(truncated)") {
		t.Errorf("Body should be marked as truncated: %q", log.Body)
	}
}

func TestLog(t *testing.T) {
	// Log は panic せずに出力することだけを確認する。
	// 出力内容は標準出力に依存するため、テストでは検証しない。
	Log(LogLevelInfo, "router", "routed", map[string]any{"event_id": "evt-1"})
}
