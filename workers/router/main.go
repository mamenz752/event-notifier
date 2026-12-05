package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"

	"github.com/mamenz752/event-notifier/packages/shared"
	"github.com/mamenz752/event-notifier/workers/router/route"
	"github.com/syumai/workers-go/cloudflare/queues"
	"github.com/syumai/workers-go/cloudflare/r2"
)

const (
	// workerName はログとリカバーログに記録する worker 名。
	workerName = "router"
	// logsBucketBinding はリカバーログを保存する R2 バケットの binding 名。
	logsBucketBinding = "LOGS_BUCKET"
)

// リカバーログに記録する理由の識別子。
const (
	reasonDecodeFailed  = "decode_failed"
	reasonInvalidEvent  = "invalid_event"
	reasonUnknownTarget = "unknown_target"
)

func main() {
	rssProducer, err := queues.NewProducer("RSS_QUEUE")
	if err != nil {
		log.Fatalf("failed to initialize RSS_QUEUE producer: %v", err)
	}
	discordProducer, err := queues.NewProducer("DISCORD_QUEUE")
	if err != nil {
		log.Fatalf("failed to initialize DISCORD_QUEUE producer: %v", err)
	}
	logsBucket, err := r2.NewBucket(logsBucketBinding)
	if err != nil {
		log.Fatalf("failed to initialize %s bucket: %v", logsBucketBinding, err)
	}

	queues.Consume(func(batch *queues.MessageBatch) error {
		return handleBatch(batch, rssProducer, discordProducer, logsBucket)
	})
}

// handleBatch は main-queue から受け取ったバッチを振り分けて各キューへ送信する。
//
// 処理できないメッセージはリカバーログとして R2 に保存してから ack する。
// バッチは return nil で正常終了させ、全体再試行が発生しないようにする。
func handleBatch(
	batch *queues.MessageBatch,
	rssProducer *queues.Producer,
	discordProducer *queues.Producer,
	logsBucket *r2.Bucket,
) error {
	// メッセージ ID ごとの振り分け先。
	targetsByMessage := map[string][]route.Target{}
	var rssMessages []*queues.MessageSendRequest
	var discordMessages []*queues.MessageSendRequest

	for _, msg := range batch.Messages {
		body, err := msg.StringBody()
		if err != nil {
			if err := saveRecoveryLog(logsBucket, shared.NewRecoveryLog(
				workerName, batch.Queue, reasonDecodeFailed, msg.ID, msg.Attempts, msg.Timestamp, nil,
			)); err != nil {
				return err
			}
			shared.Log(shared.LogLevelWarn, workerName, "recovery_log_saved", map[string]any{
				"reason":     reasonDecodeFailed,
				"message_id": msg.ID,
			})
			msg.Ack()
			continue
		}

		event, err := shared.ParseEvent([]byte(body))
		if err != nil {
			if err := saveRecoveryLog(logsBucket, shared.NewRecoveryLog(
				workerName, batch.Queue, reasonInvalidEvent, msg.ID, msg.Attempts, msg.Timestamp, []byte(body),
			)); err != nil {
				return err
			}
			shared.Log(shared.LogLevelWarn, workerName, "recovery_log_saved", map[string]any{
				"reason":     reasonInvalidEvent,
				"message_id": msg.ID,
				"error":      err.Error(),
			})
			msg.Ack()
			continue
		}

		targets := route.Targets(event.Type)
		if len(targets) == 0 {
			if err := saveRecoveryLog(logsBucket, shared.NewRecoveryLog(
				workerName, batch.Queue, reasonUnknownTarget, msg.ID, msg.Attempts, msg.Timestamp, []byte(body),
			)); err != nil {
				return err
			}
			shared.Log(shared.LogLevelWarn, workerName, "recovery_log_saved", map[string]any{
				"reason":     reasonUnknownTarget,
				"message_id": msg.ID,
				"event_type": string(event.Type),
			})
			msg.Ack()
			continue
		}

		targetsByMessage[msg.ID] = targets
		for _, target := range targets {
			switch target {
			case route.TargetRSS:
				rssMessages = append(rssMessages, queues.NewTextMessageSendRequest(body))
			case route.TargetDiscord:
				discordMessages = append(discordMessages, queues.NewTextMessageSendRequest(body))
			}
		}
		shared.Log(shared.LogLevelInfo, workerName, "routed", map[string]any{
			"message_id": msg.ID,
			"event_id":   event.ID,
			"event_type": string(event.Type),
			"targets":    targetNames(targets),
		})
	}

	// チャネルごとにまとめて送信する。
	// 送信に成功したチャネルのみを「配送済み」とみなし、
	// 振り分け先すべてが配送済みになったメッセージだけを ack する。
	delivered := map[route.Target]bool{}
	if len(rssMessages) > 0 {
		if err := rssProducer.SendBatch(rssMessages); err != nil {
			return fmt.Errorf("failed to send messages to rss-queue: %w", err)
		}
		delivered[route.TargetRSS] = true
	}
	if len(discordMessages) > 0 {
		if err := discordProducer.SendBatch(discordMessages); err != nil {
			return fmt.Errorf("failed to send messages to discord-queue: %w", err)
		}
		delivered[route.TargetDiscord] = true
	}

	for _, msg := range batch.Messages {
		targets := targetsByMessage[msg.ID]
		if len(targets) == 0 {
			// 不正メッセージはすでに ack 済み。
			continue
		}
		if allDelivered(targets, delivered) {
			msg.Ack()
		}
	}

	return nil
}

// allDelivered は振り分け先のすべてが配送済みかを返す。
func allDelivered(targets []route.Target, delivered map[route.Target]bool) bool {
	for _, target := range targets {
		if !delivered[target] {
			return false
		}
	}
	return true
}

// targetNames は振り分け先をログ用の文字列スライスへ変換する。
func targetNames(targets []route.Target) []string {
	names := make([]string, 0, len(targets))
	for _, target := range targets {
		names = append(names, string(target))
	}
	return names
}

// saveRecoveryLog はリカバーログを R2 へ保存する。
//
// 保存に失敗した場合はエラーを返し、呼び出し元はメッセージを再試行させる。
func saveRecoveryLog(bucket *r2.Bucket, entry shared.RecoveryLog) error {
	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("failed to marshal recovery log: %w", err)
	}
	if _, err := bucket.Put(entry.Key(), io.NopCloser(bytes.NewReader(data)), &r2.PutOptions{
		HTTPMetadata: r2.HTTPMetadata{ContentType: "application/json; charset=utf-8"},
	}); err != nil {
		return fmt.Errorf("failed to put recovery log: %w", err)
	}
	return nil
}
