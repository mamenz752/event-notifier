package format

import (
	"strings"

	"github.com/mamenz752/event-notifier/packages/shared"
)

const (
	// MaxContentLength は Discord の content フィールドの上限。
	MaxContentLength = 2000
	// MaxSummaryLength は Summary に割り当てる最大文字数。
	MaxSummaryLength = 300
	// ellipsis は切り詰めたときに付与する記号。
	ellipsis = "…"
)

// Notification は Discord へ送る本文を組み立てる。
//
// 形式は「タイトル / Summary / 関連リンク」の 3 要素。
// Discord の content 上限（MaxContentLength）を超える場合は、
// Summary → タイトルの順に削り、最終手段で全体を切り詰める。
func Notification(event shared.FeedEvent) string {
	title := event.Title
	summary := truncate(event.Summary, MaxSummaryLength)
	url := event.URL

	content := build(title, summary, url)
	if runeLen(content) <= MaxContentLength {
		return content
	}

	// Summary を優先して削る。
	if summary != "" {
		summary = clip(summary, runeLen(summary)-(runeLen(content)-MaxContentLength))
		content = build(title, summary, url)
		if runeLen(content) <= MaxContentLength {
			return content
		}
	}

	// それでも長ければタイトルを削る。
	if title != "" {
		title = clip(title, runeLen(title)-(runeLen(content)-MaxContentLength))
		content = build(title, summary, url)
		if runeLen(content) <= MaxContentLength {
			return content
		}
	}

	// 最終手段として全体を切り詰める。
	return clip(content, MaxContentLength)
}

// build は 3 要素を改行でつなげた本文を返す。
//
// 空の要素は改行も含めて出力しない。
func build(title string, summary string, url string) string {
	parts := make([]string, 0, 3)
	if title != "" {
		parts = append(parts, "**"+title+"**")
	}
	if summary != "" {
		parts = append(parts, summary)
	}
	if url != "" {
		parts = append(parts, url)
	}
	return strings.Join(parts, "\n")
}

// truncate は文字列を max 文字以内（省略記号を含む）に切り詰める。
func truncate(value string, max int) string {
	if max <= 0 {
		return ""
	}
	if runeLen(value) <= max {
		return value
	}
	return clip(value, max-1) + ellipsis
}

// clip は文字列を先頭から n 文字以内へ切り詰める。
func clip(value string, n int) string {
	if n <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= n {
		return value
	}
	return string(runes[:n])
}

// runeLen は文字列の文字数（ルーン数）を返す。
func runeLen(value string) int {
	return len([]rune(value))
}
