package shared

import (
	"strings"
	"testing"
	"time"
)

func TestParseEvent_Valid(t *testing.T) {
	body := []byte(`{"id":"evt-1","type":"all","title":"タイトル","url":"https://example.com/a","summary":"要約","published_at":"2026-12-06T00:00:00Z"}`)

	event, err := ParseEvent(body)
	if err != nil {
		t.Fatalf("ParseEvent returned error: %v", err)
	}
	if event.ID != "evt-1" {
		t.Errorf("ID = %q, want %q", event.ID, "evt-1")
	}
	if event.Type != EventTypeAll {
		t.Errorf("Type = %q, want %q", event.Type, EventTypeAll)
	}
	if event.Title != "タイトル" {
		t.Errorf("Title = %q, want %q", event.Title, "タイトル")
	}
	if event.URL != "https://example.com/a" {
		t.Errorf("URL = %q, want %q", event.URL, "https://example.com/a")
	}
	if event.Summary != "要約" {
		t.Errorf("Summary = %q, want %q", event.Summary, "要約")
	}
	want := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	if !event.PublishedAt.Equal(want) {
		t.Errorf("PublishedAt = %v, want %v", event.PublishedAt, want)
	}
}

func TestParseEvent_MinimalFields(t *testing.T) {
	// id / summary / published_at は任意。
	body := []byte(`{"type":"rss","title":"タイトル","url":"https://example.com/a"}`)

	event, err := ParseEvent(body)
	if err != nil {
		t.Fatalf("ParseEvent returned error: %v", err)
	}
	if event.ID != "" {
		t.Errorf("ID = %q, want empty", event.ID)
	}
	if event.Summary != "" {
		t.Errorf("Summary = %q, want empty", event.Summary)
	}
	if !event.PublishedAt.IsZero() {
		t.Errorf("PublishedAt = %v, want zero", event.PublishedAt)
	}
}

func TestParseEvent_Invalid(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"壊れた JSON", `{"type":`},
		{"未知の type", `{"type":"unknown","title":"t","url":"https://example.com"}`},
		{"type がない", `{"title":"t","url":"https://example.com"}`},
		{"title が空", `{"type":"rss","title":"   ","url":"https://example.com"}`},
		{"title がない", `{"type":"rss","url":"https://example.com"}`},
		{"url が空", `{"type":"rss","title":"t","url":""}`},
		{"url が相対", `{"type":"rss","title":"t","url":"/relative"}`},
		{"url の scheme が不正", `{"type":"rss","title":"t","url":"ftp://example.com/a"}`},
		{"url が host を含まない", `{"type":"rss","title":"t","url":"https://"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseEvent([]byte(tt.body)); err == nil {
				t.Error("ParseEvent should return error")
			}
		})
	}
}

func TestMarshalEvent(t *testing.T) {
	event := FeedEvent{
		ID:    "evt-1",
		Type:  EventTypeRSS,
		Title: "タイトル",
		URL:   "https://example.com/a",
	}

	data, err := MarshalEvent(event)
	if err != nil {
		t.Fatalf("MarshalEvent returned error: %v", err)
	}
	if strings.Contains(string(data), "summary") {
		t.Errorf("summary should be omitted when empty: %s", data)
	}

	event.Summary = "要約"
	data, err = MarshalEvent(event)
	if err != nil {
		t.Fatalf("MarshalEvent returned error: %v", err)
	}
	if !strings.Contains(string(data), `"summary":"要約"`) {
		t.Errorf("summary should be included: %s", data)
	}
}

func TestMarshalEvent_RoundTrip(t *testing.T) {
	event := FeedEvent{
		ID:          "evt-1",
		Type:        EventTypeDiscord,
		Title:       "タイトル",
		URL:         "https://example.com/a",
		Summary:     "要約",
		PublishedAt: time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC),
	}

	data, err := MarshalEvent(event)
	if err != nil {
		t.Fatalf("MarshalEvent returned error: %v", err)
	}
	got, err := ParseEvent(data)
	if err != nil {
		t.Fatalf("ParseEvent returned error: %v", err)
	}
	if got.ID != event.ID || got.Type != event.Type || got.Title != event.Title ||
		got.URL != event.URL || got.Summary != event.Summary {
		t.Errorf("round trip mismatch: got %+v, want %+v", got, event)
	}
	if !got.PublishedAt.Equal(event.PublishedAt) {
		t.Errorf("PublishedAt = %v, want %v", got.PublishedAt, event.PublishedAt)
	}
}
