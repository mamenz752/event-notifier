package route

import (
	"github.com/mamenz752/event-notifier/packages/shared"
)

// Target は振り分け先を表す。
type Target string

const (
	// TargetRSS は rss-queue を指す。
	TargetRSS Target = "rss"
	// TargetDiscord は discord-queue を指す。
	TargetDiscord Target = "discord"
)

// Targets はイベント種別に対応する振り分け先を返す。
//
// "all" は両方のキューへ同一イベントを複製配送する。
// 未知の種別では nil を返す（呼び出し側は不正メッセージとして扱う）。
func Targets(eventType shared.EventType) []Target {
	switch eventType {
	case shared.EventTypeRSS:
		return []Target{TargetRSS}
	case shared.EventTypeDiscord:
		return []Target{TargetDiscord}
	case shared.EventTypeAll:
		return []Target{TargetRSS, TargetDiscord}
	default:
		return nil
	}
}

// Contains は targets に target が含まれるかを返す。
func Contains(targets []Target, target Target) bool {
	for _, t := range targets {
		if t == target {
			return true
		}
	}
	return false
}
