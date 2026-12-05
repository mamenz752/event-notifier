package shared

import (
	"fmt"
	"time"
)

// MaxRecoveryBodyBytes はリカバーログに記録する元メッセージ本文の最大バイト数。
//
// キューに載せられるメッセージは最大 128KB あるため、そのまま記録すると
// 1 ファイルで R2 の容量を消費しすぎてしまう。超えた分は切り詰めて記録する。
const MaxRecoveryBodyBytes = 4096

// RecoveryLog は処理できなかったメッセージを R2 へ記録するための構造体。
//
// 壊れたメッセージを握り潰すと原因が追えないため、
// 専用バケット（event-logs）へ JSON として保存してから ack する。
type RecoveryLog struct {
	// LoggedAt はこのログを記録した時刻。
	LoggedAt time.Time `json:"logged_at"`
	// Worker は記録した worker 名。
	Worker string `json:"worker"`
	// Queue はメッセージを取得したキュー名。
	Queue string `json:"queue"`
	// Reason は処理できなかった理由（機械可読な識別子）。
	Reason string `json:"reason"`
	// MessageID はキューが割り当てたメッセージ ID。
	MessageID string `json:"message_id"`
	// Attempts は再試行回数。
	Attempts int `json:"attempts"`
	// ReceivedAt はメッセージの受信時刻。
	ReceivedAt time.Time `json:"received_at"`
	// Body は元メッセージの本文。MaxRecoveryBodyBytes で打ち切られる。
	Body string `json:"body"`
	// Detail は補足情報（HTTP ステータスや応答本文など）。任意。
	Detail string `json:"detail,omitempty"`
}

// NewRecoveryLog はリカバーログのインスタンスを生成する。
//
// body が MaxRecoveryBodyBytes を超える場合は切り詰め、切り詰めたことを示す印を付ける。
func NewRecoveryLog(
	worker string,
	queue string,
	reason string,
	messageID string,
	attempts int,
	receivedAt time.Time,
	body []byte,
) RecoveryLog {
	return RecoveryLog{
		LoggedAt:   time.Now().UTC(),
		Worker:     worker,
		Queue:      queue,
		Reason:     reason,
		MessageID:  messageID,
		Attempts:   attempts,
		ReceivedAt: receivedAt,
		Body:       truncateBody(body),
	}
}

// Key はリカバーログを保存する R2 オブジェクトのキーを返す。
//
// 日付でシャードしたうえで、1 メッセージ 1 ファイルとする。
func (l RecoveryLog) Key() string {
	date := l.LoggedAt.UTC().Format("2006/01/02")
	name := l.MessageID
	if name == "" {
		// メッセージ ID が無い場合は記録時刻で一意性を確保する。
		name = fmt.Sprintf("%d", l.LoggedAt.UTC().UnixNano())
	}
	return fmt.Sprintf("logs/%s/%s.json", date, name)
}

// truncateBody は本文を MaxRecoveryBodyBytes 以内に切り詰める。
func truncateBody(body []byte) string {
	if len(body) <= MaxRecoveryBodyBytes {
		return string(body)
	}
	return string(body[:MaxRecoveryBodyBytes]) + "...(truncated)"
}
