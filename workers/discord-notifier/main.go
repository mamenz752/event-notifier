package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/mamenz752/event-notifier/packages/shared"
	"github.com/mamenz752/event-notifier/workers/discord-notifier/format"
	"github.com/syumai/workers-go/cloudflare"
	"github.com/syumai/workers-go/cloudflare/fetch"
	"github.com/syumai/workers-go/cloudflare/queues"
	"github.com/syumai/workers-go/cloudflare/r2"
)

const (
	// workerName はログとリカバーログに記録する worker 名。
	workerName = "discord-notifier"
	// logsBucketBinding はリカバーログを保存する R2 バケットの binding 名。
	logsBucketBinding = "LOGS_BUCKET"
	// webhookBinding は Discord Incoming Webhook URL を示す環境変数名。
	webhookBinding = "DISCORD_WEBHOOK_URL"
	// baseRetryDelay は再試行までの基本待ち時間。
	baseRetryDelay = 5 * time.Second
	// maxRetryDelay は再試行までの待ち時間の上限。
	maxRetryDelay = 5 * time.Minute
)

// リカバーログに記録する理由の識別子。
const (
	reasonDecodeFailed  = "decode_failed"
	reasonInvalidEvent  = "invalid_event"
	reasonDiscordClient = "discord_client_error"
)

func main() {
	logsBucket, err := r2.NewBucket(logsBucketBinding)
	if err != nil {
		log.Fatalf("failed to initialize %s bucket: %v", logsBucketBinding, err)
	}
	webhookURL := cloudflare.Getenv(webhookBinding)
	if webhookURL == "" {
		log.Fatalf("%s is not set", webhookBinding)
	}
	client := fetch.NewClient().HTTPClient(fetch.RedirectModeFollow)

	queues.Consume(func(batch *queues.MessageBatch) error {
		return handleBatch(batch, client, webhookURL, logsBucket)
	})
}

// handleBatch は discord-queue から受け取ったイベントを Discord へ通知する。
//
// メッセージ単位の ack / retry を使い、バッチ全体の再試行を発生させない。
// 恒久的な失敗（4xx）はリカバーログとして保存してから ack する。
func handleBatch(
	batch *queues.MessageBatch,
	client *http.Client,
	webhookURL string,
	logsBucket *r2.Bucket,
) error {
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

		content := format.Notification(event)
		status, responseBody, err := post(client, webhookURL, content)
		switch {
		case err != nil:
			// 通信エラーは一時的な失敗として再試行する。
			msg.Retry(queues.WithRetryDelay(retryDelay(msg.Attempts)))
			shared.Log(shared.LogLevelError, workerName, "notification_failed", map[string]any{
				"message_id": msg.ID,
				"event_id":   event.ID,
				"error":      err.Error(),
			})
		case status == http.StatusTooManyRequests:
			// レート制限は Discord が指定した待ち時間を尊重する。
			msg.Retry(queues.WithRetryDelay(retryAfter(responseBody)))
			shared.Log(shared.LogLevelWarn, workerName, "notification_rate_limited", map[string]any{
				"message_id": msg.ID,
				"event_id":   event.ID,
				"status":     status,
			})
		case status >= 500:
			msg.Retry(queues.WithRetryDelay(retryDelay(msg.Attempts)))
			shared.Log(shared.LogLevelError, workerName, "notification_failed", map[string]any{
				"message_id": msg.ID,
				"event_id":   event.ID,
				"status":     status,
			})
		case status >= 400:
			// 恒久的な失敗。再試行しても成功しないため記録して ack する。
			entry := shared.NewRecoveryLog(
				workerName, batch.Queue, reasonDiscordClient, msg.ID, msg.Attempts, msg.Timestamp, []byte(body),
			)
			entry.Detail = fmt.Sprintf("status=%d body=%s", status, string(responseBody))
			if err := saveRecoveryLog(logsBucket, entry); err != nil {
				return err
			}
			shared.Log(shared.LogLevelError, workerName, "recovery_log_saved", map[string]any{
				"reason":     reasonDiscordClient,
				"message_id": msg.ID,
				"status":     status,
			})
			msg.Ack()
		default:
			msg.Ack()
			shared.Log(shared.LogLevelInfo, workerName, "notified", map[string]any{
				"message_id": msg.ID,
				"event_id":   event.ID,
				"status":     status,
			})
		}
	}
	return nil
}

// post は Discord Incoming Webhook へ本文を送信する。
//
// 返り値は HTTP ステータス、応答本文、エラー。
func post(client *http.Client, webhookURL string, content string) (int, []byte, error) {
	payload, err := json.Marshal(map[string]string{"content": content})
	if err != nil {
		return 0, nil, fmt.Errorf("failed to marshal payload: %w", err)
	}
	request, err := http.NewRequestWithContext(context.Background(), http.MethodPost, webhookURL, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, fmt.Errorf("failed to create request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := client.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to send webhook: %w", err)
	}
	defer response.Body.Close()

	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return response.StatusCode, nil, nil
	}
	return response.StatusCode, responseBody, nil
}

// retryAfter は 429 応答から再試行までの待ち時間を求める。
//
// Discord は {"retry_after": 1.64}（秒）を返す。
// 取得できない場合は既定の待ち時間を使う。
func retryAfter(responseBody []byte) time.Duration {
	var payload struct {
		RetryAfter float64 `json:"retry_after"`
	}
	if err := json.Unmarshal(responseBody, &payload); err == nil && payload.RetryAfter > 0 {
		return time.Duration(payload.RetryAfter * float64(time.Second))
	}
	return baseRetryDelay
}

// retryDelay は再試行までの待ち時間を指数バックオフで求める。
func retryDelay(attempts int) time.Duration {
	delay := baseRetryDelay
	for i := 1; i < attempts; i++ {
		if delay >= maxRetryDelay {
			return maxRetryDelay
		}
		delay *= 2
	}
	if delay > maxRetryDelay {
		return maxRetryDelay
	}
	return delay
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
