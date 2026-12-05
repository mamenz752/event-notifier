package format

import (
	"strings"
	"testing"

	"github.com/mamenz752/event-notifier/packages/shared"
)

func TestNotification(t *testing.T) {
	event := shared.FeedEvent{
		Title:   "記事タイトル",
		Summary: "記事の要約",
		URL:     "https://example.com/a",
	}

	got := Notification(event)

	want := "**記事タイトル**\n記事の要約\nhttps://example.com/a"
	if got != want {
		t.Errorf("Notification() = %q, want %q", got, want)
	}
}

func TestNotification_WithoutSummary(t *testing.T) {
	event := shared.FeedEvent{
		Title: "記事タイトル",
		URL:   "https://example.com/a",
	}

	got := Notification(event)

	want := "**記事タイトル**\nhttps://example.com/a"
	if got != want {
		t.Errorf("Notification() = %q, want %q", got, want)
	}
}

func TestNotification_TruncatesSummary(t *testing.T) {
	event := shared.FeedEvent{
		Title:   "記事タイトル",
		Summary: strings.Repeat("あ", MaxSummaryLength+100),
		URL:     "https://example.com/a",
	}

	got := Notification(event)

	lines := strings.Split(got, "\n")
	if len(lines) != 3 {
		t.Fatalf("Notification() should have 3 lines, got %d: %q", len(lines), got)
	}
	if runeLen(lines[1]) != MaxSummaryLength {
		t.Errorf("summary length = %d, want %d", runeLen(lines[1]), MaxSummaryLength)
	}
	if !strings.HasSuffix(lines[1], ellipsis) {
		t.Errorf("summary should end with ellipsis: %q", lines[1])
	}
}

func TestNotification_RespectsContentLimit(t *testing.T) {
	event := shared.FeedEvent{
		Title:   strings.Repeat("あ", 500),
		Summary: strings.Repeat("い", MaxSummaryLength),
		URL:     "https://example.com/a",
	}

	got := Notification(event)

	if runeLen(got) > MaxContentLength {
		t.Errorf("Notification() length = %d, want <= %d", runeLen(got), MaxContentLength)
	}
	if !strings.Contains(got, "https://example.com/a") {
		t.Errorf("Notification() should keep the url: %q", got)
	}
}

func TestNotification_KeepsURLWhenTooLong(t *testing.T) {
	event := shared.FeedEvent{
		Title:   strings.Repeat("あ", 3000),
		Summary: strings.Repeat("い", 300),
		URL:     "https://example.com/a",
	}

	got := Notification(event)

	if runeLen(got) > MaxContentLength {
		t.Errorf("Notification() length = %d, want <= %d", runeLen(got), MaxContentLength)
	}
	if !strings.HasSuffix(got, "https://example.com/a") {
		t.Errorf("Notification() should keep the url at the end: %q", got)
	}
}

func TestNotification_ExtremelyLongURL(t *testing.T) {
	event := shared.FeedEvent{
		Title: "記事タイトル",
		URL:   "https://example.com/" + strings.Repeat("a", MaxContentLength),
	}

	got := Notification(event)

	if runeLen(got) > MaxContentLength {
		t.Errorf("Notification() length = %d, want <= %d", runeLen(got), MaxContentLength)
	}
}

func TestNotification_Multibyte(t *testing.T) {
	event := shared.FeedEvent{
		Title:   "日本語のタイトル",
		Summary: "日本語の要約",
		URL:     "https://example.com/日本語",
	}

	got := Notification(event)

	if !strings.Contains(got, "日本語のタイトル") {
		t.Errorf("Notification() should keep multibyte title: %q", got)
	}
	if !strings.Contains(got, "https://example.com/日本語") {
		t.Errorf("Notification() should keep multibyte url: %q", got)
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("abc", 10); got != "abc" {
		t.Errorf("truncate() = %q, want %q", got, "abc")
	}
	if got := truncate("abcdef", 3); got != "ab"+ellipsis {
		t.Errorf("truncate() = %q, want %q", got, "ab"+ellipsis)
	}
	if got := truncate("abc", 0); got != "" {
		t.Errorf("truncate() = %q, want empty", got)
	}
}

func TestClip(t *testing.T) {
	if got := clip("abcdef", 3); got != "abc" {
		t.Errorf("clip() = %q, want %q", got, "abc")
	}
	if got := clip("abc", 10); got != "abc" {
		t.Errorf("clip() = %q, want %q", got, "abc")
	}
	if got := clip("abc", 0); got != "" {
		t.Errorf("clip() = %q, want empty", got)
	}
	if got := clip("abc", -1); got != "" {
		t.Errorf("clip() = %q, want empty", got)
	}
}
