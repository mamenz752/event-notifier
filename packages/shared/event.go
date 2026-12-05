package shared

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// EventType はイベントの配信先を表す種別。
//
// router はこの値应根据振り分け先（rss-queue / discord-queue）を決定する。
type EventType string

const (
	// EventTypeRSS は RSS フィードへの配信のみを行う。
	EventTypeRSS EventType = "rss"
	// EventTypeDiscord は Discord 通知のみを行う。
	EventTypeDiscord EventType = "discord"
	// EventTypeAll は RSS フィードと Discord 通知の両方を行う。
	EventTypeAll EventType = "all"
)

// FeedEvent はキュー間で受け渡されるイベントの共通スキーマ。
//
// 全 worker が依存するため、変更時は影響範囲を確認すること。
type FeedEvent struct {
	// ID はイベントを一意に識別する内部 ID。
	// 任意であり、ログの追跡とリカバーログの識別にのみ用いる。
	ID string `json:"id"`
	// Type は配信先を決める種別。
	Type EventType `json:"type"`
	// Title はイベントのタイトル。必須。
	Title string `json:"title"`
	// URL はイベントの関連リンク。必須。
	URL string `json:"url"`
	// Summary はイベントの概要。任意。
	Summary string `json:"summary,omitempty"`
	// PublishedAt はイベントの発生時刻。任意。
	// ゼロ値の場合、受信側のキュー受信時刻で補完する。
	PublishedAt time.Time `json:"published_at"`
}

// ParseEvent はキューに載った JSON 文字列を FeedEvent として解釈する。
//
// JSON のパースに失敗した場合、または検証に失敗した場合はエラーを返す。
// 呼び出し側はこのエラーを「処理できないメッセージ」として扱うこと。
func ParseEvent(body []byte) (FeedEvent, error) {
	var event FeedEvent
	if err := json.Unmarshal(body, &event); err != nil {
		return FeedEvent{}, fmt.Errorf("failed to unmarshal event: %w", err)
	}
	if err := event.Validate(); err != nil {
		return FeedEvent{}, fmt.Errorf("invalid event: %w", err)
	}
	return event, nil
}

// MarshalEvent は FeedEvent をキューに載せる JSON 文字列へシリアライズする。
func MarshalEvent(event FeedEvent) ([]byte, error) {
	data, err := json.Marshal(event)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal event: %w", err)
	}
	return data, nil
}

// Validate はイベントが配信に足せる内容かを検証する。
//
// 必須項目は type / title / url の 3 つ。
// id・summary・published_at は任意であり、欠落しても配信は可能とする。
func (e FeedEvent) Validate() error {
	switch e.Type {
	case EventTypeRSS, EventTypeDiscord, EventTypeAll:
	default:
		return fmt.Errorf("unknown event type: %q", string(e.Type))
	}
	if strings.TrimSpace(e.Title) == "" {
		return fmt.Errorf("title must not be empty")
	}
	if err := validateURL(e.URL); err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	return nil
}

// validateURL は URL が配信に足せる絶対 URL かを検証する。
func validateURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("url must not be empty")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("failed to parse url: %w", err)
	}
	switch parsed.Scheme {
	case "http", "https":
	default:
		return fmt.Errorf("url scheme must be http or https: %q", parsed.Scheme)
	}
	if parsed.Host == "" {
		return fmt.Errorf("url must include host")
	}
	return nil
}
