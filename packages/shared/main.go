package shared

import "time"

type EventType string

const (
	EventTypeRSS     EventType = "rss"
	EventTypeDiscord EventType = "discord"
	EventTypeAll     EventType = "all"
)

type FeedEvent struct {
	ID          string    `json:"id"`
	Type        EventType `json:"type"`
	Title       string    `json:"title"`
	URL         string    `json:"url"`
	Summary     string    `json:"summary.omitempty"`
	PublishedAt time.Time `json:"published_at"`
}
