package feed

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"sort"
	"strings"
	"time"
)

// DefaultItemLimit は保持する item の最大件数。
const DefaultItemLimit = 100

// Meta は RSS チャネル（channel 要素）のメタデータ。
type Meta struct {
	// Title はフィードのタイトル。
	Title string
	// Link はフィード自身の URL。
	Link string
	// Description はフィードの説明。
	Description string
	// Language はフィードの言語。
	Language string
}

// Item は RSS の item 要素。
type Item struct {
	// Title は item のタイトル。
	Title string
	// Link は item の関連リンク。
	Link string
	// GUID は item の一意識別子。本実装では URL を用いる。
	GUID string
	// PubDate は item の発行日時。
	PubDate time.Time
	// Description は item の概要。
	Description string
}

// rssDocument は既存 feed.xml のパースに用いる構造体。
type rssDocument struct {
	XMLName xml.Name `xml:"rss"`
	Channel struct {
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

// rssItem は既存 feed.xml の item 要素の構造体。
type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	GUID        string `xml:"guid"`
	PubDate     string `xml:"pubDate"`
	Description string `xml:"description"`
}

// Parse は既存 feed.xml をパースして item 一覧を返す。
//
// 壊れている XML の場合はエラーを返す。
// 呼び出し側はこのエラーを検知して既存データを退避し、新規に生成する。
func Parse(document string) ([]Item, error) {
	var parsed rssDocument
	if err := xml.Unmarshal([]byte(document), &parsed); err != nil {
		return nil, fmt.Errorf("failed to parse feed document: %w", err)
	}

	items := make([]Item, 0, len(parsed.Channel.Items))
	for _, raw := range parsed.Channel.Items {
		items = append(items, Item{
			Title:       raw.Title,
			Link:        raw.Link,
			GUID:        raw.GUID,
			PubDate:     parsePubDate(raw.PubDate),
			Description: raw.Description,
		})
	}
	return items, nil
}

// parsePubDate は RSS の pubDate 表記を time.Time へ変換する。
//
// 解析できない場合はゼロ値を返す。
func parsePubDate(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

// Merge は既存 item と新着 item をマージし、重複を除いて新しい順に並べる。
//
// 重複判定には GUID（無ければ Link）を用いる。
// 同じキーの場合は新着側の item を採用する（at-least-once による再配信を想定）。
// limit が 0 以上の場合は先頭から limit 件に制限する。
func Merge(existing []Item, incoming []Item, limit int) []Item {
	seen := map[string]bool{}
	merged := make([]Item, 0, len(existing)+len(incoming))

	// 新着イベントを優先するため、追加分を先に積む。
	// 発行日時が同じ場合は新しいイベントが前に来る。
	for _, item := range append(append([]Item{}, incoming...), existing...) {
		key := Key(item)
		if key != "" {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		merged = append(merged, item)
	}

	sortByPubDateDesc(merged)

	if limit > 0 && len(merged) > limit {
		merged = merged[:limit]
	}
	return merged
}

// sortByPubDateDesc は発行日時の新しい順に並べ替える（安定ソート）。
func sortByPubDateDesc(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].PubDate.After(items[j].PubDate)
	})
}

// Key は item の一意識別キーを返す。
//
// GUID を優先し、無ければ Link を用いる。
// どちらも無い場合は空文字を返す（重複判定の対象外となる）。
func Key(item Item) string {
	if item.GUID != "" {
		return item.GUID
	}
	return item.Link
}

// Build は item 一覧から feed.xml の XML を生成する。
//
// lastBuildDate には now を用いる。
func Build(items []Item, meta Meta, now time.Time) string {
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	buf.WriteString(`<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">` + "\n")
	buf.WriteString("  <channel>\n")

	writeElement(&buf, "    ", "title", meta.Title)
	writeElement(&buf, "    ", "link", meta.Link)
	writeElement(&buf, "    ", "description", meta.Description)
	writeElement(&buf, "    ", "language", meta.Language)
	writeElement(&buf, "    ", "lastBuildDate", now.Format(time.RFC1123Z))
	fmt.Fprintf(&buf, "    <atom:link href=\"%s\" rel=\"self\" type=\"application/rss+xml\"/>\n", escape(meta.Link))

	for _, item := range items {
		buf.WriteString("    <item>\n")
		writeElement(&buf, "      ", "title", item.Title)
		writeElement(&buf, "      ", "link", item.Link)
		fmt.Fprintf(&buf, "      <guid isPermaLink=\"true\">%s</guid>\n", escape(item.GUID))
		writeElement(&buf, "      ", "pubDate", item.PubDate.Format(time.RFC1123Z))
		writeElement(&buf, "      ", "description", item.Description)
		buf.WriteString("    </item>\n")
	}

	buf.WriteString("  </channel>\n")
	buf.WriteString("</rss>\n")
	return buf.String()
}

// writeElement は XML 要素を 1 行で書き出す。
func writeElement(buf *bytes.Buffer, indent string, name string, value string) {
	fmt.Fprintf(buf, "%s<%s>%s</%s>\n", indent, name, escape(value), name)
}

// escape は XML として安全に使えるように値をエスケープする。
func escape(value string) string {
	var buf bytes.Buffer
	if err := xml.EscapeText(&buf, []byte(value)); err != nil {
		return ""
	}
	return buf.String()
}
