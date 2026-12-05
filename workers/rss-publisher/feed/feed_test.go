package feed

import (
	"strings"
	"testing"
	"time"
)

func mustTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC1123Z, value)
	if err != nil {
		t.Fatalf("failed to parse time %q: %v", value, err)
	}
	return parsed
}

func TestParse(t *testing.T) {
	document := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">
  <channel>
    <title>テストフィード</title>
    <link>https://example.com/feed.xml</link>
    <description>説明</description>
    <language>ja</language>
    <lastBuildDate>Sun, 06 Dec 2026 00:00:00 +0000</lastBuildDate>
    <atom:link href="https://example.com/feed.xml" rel="self" type="application/rss+xml"/>
    <item>
      <title>記事1</title>
      <link>https://example.com/1</link>
      <guid isPermaLink="true">https://example.com/1</guid>
      <pubDate>Sun, 06 Dec 2026 00:00:00 +0000</pubDate>
      <description>要約1</description>
    </item>
    <item>
      <title>記事2</title>
      <link>https://example.com/2</link>
      <guid isPermaLink="true">https://example.com/2</guid>
      <pubDate>Sat, 05 Dec 2026 00:00:00 +0000</pubDate>
      <description>要約2</description>
    </item>
  </channel>
</rss>
`

	items, err := Parse(document)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(items))
	}
	if items[0].Title != "記事1" {
		t.Errorf("items[0].Title = %q, want %q", items[0].Title, "記事1")
	}
	if items[0].GUID != "https://example.com/1" {
		t.Errorf("items[0].GUID = %q, want %q", items[0].GUID, "https://example.com/1")
	}
	if items[0].Description != "要約1" {
		t.Errorf("items[0].Description = %q, want %q", items[0].Description, "要約1")
	}
	want := mustTime(t, "Sun, 06 Dec 2026 00:00:00 +0000")
	if !items[0].PubDate.Equal(want) {
		t.Errorf("items[0].PubDate = %v, want %v", items[0].PubDate, want)
	}
}

func TestParse_Broken(t *testing.T) {
	if _, err := Parse(`<rss><channel><item></channel></rss>`); err == nil {
		t.Error("Parse should return error for broken document")
	}
}

func TestParse_EmptyDocument(t *testing.T) {
	// item を持たない document は空の item 一覧を返す。
	items, err := Parse(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>t</title></channel></rss>`)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	if len(items) != 0 {
		t.Errorf("len(items) = %d, want 0", len(items))
	}
}

func TestMerge_DeduplicatesByGUID(t *testing.T) {
	existing := []Item{
		{Title: "既存", GUID: "https://example.com/1", PubDate: mustTime(t, "Sun, 06 Dec 2026 00:00:00 +0000")},
	}
	incoming := []Item{
		{Title: "重複", GUID: "https://example.com/1", PubDate: mustTime(t, "Sun, 06 Dec 2026 01:00:00 +0000")},
		{Title: "新規", GUID: "https://example.com/2", PubDate: mustTime(t, "Sun, 06 Dec 2026 02:00:00 +0000")},
	}

	merged := Merge(existing, incoming, 10)

	if len(merged) != 2 {
		t.Fatalf("len(merged) = %d, want 2: %+v", len(merged), merged)
	}
	if merged[0].GUID != "https://example.com/2" {
		t.Errorf("merged[0].GUID = %q, want %q", merged[0].GUID, "https://example.com/2")
	}
	if merged[1].GUID != "https://example.com/1" {
		t.Errorf("merged[1].GUID = %q, want %q", merged[1].GUID, "https://example.com/1")
	}
	// 重複した要素は新着側の値で上書きされる。
	if merged[1].Title != "重複" {
		t.Errorf("merged[1].Title = %q, want %q", merged[1].Title, "重複")
	}
}

func TestMerge_SortsByPubDateDesc(t *testing.T) {
	items := Merge(nil, []Item{
		{Title: "古い", GUID: "a", PubDate: mustTime(t, "Fri, 04 Dec 2026 00:00:00 +0000")},
		{Title: "新しい", GUID: "b", PubDate: mustTime(t, "Sun, 06 Dec 2026 00:00:00 +0000")},
		{Title: "中間", GUID: "c", PubDate: mustTime(t, "Sat, 05 Dec 2026 00:00:00 +0000")},
	}, 10)

	if items[0].Title != "新しい" || items[1].Title != "中間" || items[2].Title != "古い" {
		t.Errorf("unexpected order: %v, %v, %v", items[0].Title, items[1].Title, items[2].Title)
	}
}

func TestMerge_Limits(t *testing.T) {
	incoming := make([]Item, 0, 5)
	for i := 0; i < 5; i++ {
		incoming = append(incoming, Item{
			Title:   "記事",
			GUID:    string(rune('a' + i)),
			PubDate: mustTime(t, "Sun, 06 Dec 2026 00:00:00 +0000").Add(time.Duration(i) * time.Minute),
		})
	}

	merged := Merge(nil, incoming, 3)
	if len(merged) != 3 {
		t.Fatalf("len(merged) = %d, want 3", len(merged))
	}
	// 上限内の最新順。
	if merged[0].GUID != "e" {
		t.Errorf("merged[0].GUID = %q, want %q", merged[0].GUID, "e")
	}
}

func TestMerge_NoLimit(t *testing.T) {
	incoming := []Item{
		{Title: "a", GUID: "a"},
		{Title: "b", GUID: "b"},
	}
	if merged := Merge(nil, incoming, 0); len(merged) != 2 {
		t.Errorf("len(merged) = %d, want 2", len(merged))
	}
}

func TestBuild(t *testing.T) {
	meta := Meta{
		Title:       "テストフィード",
		Link:        "https://example.com/feed.xml",
		Description: "説明",
		Language:    "ja",
	}
	items := []Item{
		{
			Title:       "記事1",
			Link:        "https://example.com/1",
			GUID:        "https://example.com/1",
			PubDate:     mustTime(t, "Sun, 06 Dec 2026 00:00:00 +0000"),
			Description: "要約1",
		},
	}
	now := mustTime(t, "Sun, 06 Dec 2026 12:00:00 +0000")

	document := Build(items, meta, now)

	wantParts := []string{
		`<?xml version="1.0" encoding="UTF-8"?>`,
		`<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">`,
		`<title>テストフィード</title>`,
		`<link>https://example.com/feed.xml</link>`,
		`<description>説明</description>`,
		`<language>ja</language>`,
		`<lastBuildDate>Sun, 06 Dec 2026 12:00:00 +0000</lastBuildDate>`,
		`<atom:link href="https://example.com/feed.xml" rel="self" type="application/rss+xml"/>`,
		`<title>記事1</title>`,
		`<guid isPermaLink="true">https://example.com/1</guid>`,
		`<pubDate>Sun, 06 Dec 2026 00:00:00 +0000</pubDate>`,
		`<description>要約1</description>`,
		"</rss>",
	}
	for _, want := range wantParts {
		if !strings.Contains(document, want) {
			t.Errorf("document should contain %q:\n%s", want, document)
		}
	}
}

func TestBuild_Escapes(t *testing.T) {
	meta := Meta{Title: "A & B", Link: "https://example.com/feed.xml", Description: "<desc>", Language: "ja"}
	items := []Item{
		{Title: "T & T", Link: "https://example.com/1?a=1&b=2", GUID: "https://example.com/1", Description: "d<x>"},
	}

	document := Build(items, meta, time.Now())

	if strings.Contains(document, "<desc>") {
		t.Errorf("description should be escaped:\n%s", document)
	}
	if !strings.Contains(document, "T &amp; T") {
		t.Errorf("ampersand should be escaped:\n%s", document)
	}
	if !strings.Contains(document, "a=1&amp;b=2") {
		t.Errorf("query ampersand should be escaped:\n%s", document)
	}
}

func TestBuild_RoundTrip(t *testing.T) {
	meta := Meta{
		Title:       "テストフィード",
		Link:        "https://example.com/feed.xml",
		Description: "説明",
		Language:    "ja",
	}
	items := []Item{
		{
			Title:       "記事1",
			Link:        "https://example.com/1",
			GUID:        "https://example.com/1",
			PubDate:     mustTime(t, "Sun, 06 Dec 2026 00:00:00 +0000"),
			Description: "要約1",
		},
	}

	document := Build(items, meta, mustTime(t, "Sun, 06 Dec 2026 12:00:00 +0000"))

	parsed, err := Parse(document)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	if len(parsed) != 1 {
		t.Fatalf("len(parsed) = %d, want 1", len(parsed))
	}
	if parsed[0].Title != items[0].Title {
		t.Errorf("Title = %q, want %q", parsed[0].Title, items[0].Title)
	}
	if parsed[0].GUID != items[0].GUID {
		t.Errorf("GUID = %q, want %q", parsed[0].GUID, items[0].GUID)
	}
	if !parsed[0].PubDate.Equal(items[0].PubDate) {
		t.Errorf("PubDate = %v, want %v", parsed[0].PubDate, items[0].PubDate)
	}
	if parsed[0].Description != items[0].Description {
		t.Errorf("Description = %q, want %q", parsed[0].Description, items[0].Description)
	}
}

func TestKey(t *testing.T) {
	if got := Key(Item{GUID: "guid", Link: "link"}); got != "guid" {
		t.Errorf("Key() = %q, want %q", got, "guid")
	}
	if got := Key(Item{Link: "link"}); got != "link" {
		t.Errorf("Key() = %q, want %q", got, "link")
	}
	if got := Key(Item{}); got != "" {
		t.Errorf("Key() = %q, want empty", got)
	}
}
