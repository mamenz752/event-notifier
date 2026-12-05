package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/mamenz752/event-notifier/packages/shared"
	"github.com/mamenz752/event-notifier/workers/rss-publisher/feed"
	"github.com/syumai/workers-go/cloudflare"
	"github.com/syumai/workers-go/cloudflare/queues"
	"github.com/syumai/workers-go/cloudflare/r2"
)

const (
	// workerName はログとリカバーログに記録する worker 名。
	workerName = "rss-publisher"
	// feedBucketBinding は RSS フィードを保存する R2 バケットの binding 名。
	feedBucketBinding = "RSS_BUCKET"
	// logsBucketBinding はリカバーログを保存する R2 バケットの binding 名。
	logsBucketBinding = "LOGS_BUCKET"
	// feedKey は R2 バケット内で RSS フィードを保持するキー。
	feedKey = "feed.xml"
	// feedURLBinding はフィード自身の URL を示す環境変数名。
	// アカウント固有の r2.dev URL のため環境ごとに異なる。
	feedURLBinding = "FEED_URL"
)

// フィードのメタデータ。
// 環境依存しない値（XML 本文）はコードに固定する。
const (
	feedTitle       = "event-notifier"
	feedDescription = "X / Qiita / Zenn 等の新着イベント"
	feedLanguage    = "ja"
)

// リカバーログに記録する理由の識別子。
const (
	reasonDecodeFailed = "decode_failed"
	reasonInvalidEvent = "invalid_event"
)

func main() {
	feedBucket, err := r2.NewBucket(feedBucketBinding)
	if err != nil {
		log.Fatalf("failed to initialize %s bucket: %v", feedBucketBinding, err)
	}
	logsBucket, err := r2.NewBucket(logsBucketBinding)
	if err != nil {
		log.Fatalf("failed to initialize %s bucket: %v", logsBucketBinding, err)
	}
	feedURL := cloudflare.Getenv(feedURLBinding)
	if feedURL == "" {
		log.Fatalf("%s is not set", feedURLBinding)
	}

	meta := feed.Meta{
		Title:       feedTitle,
		Link:        feedURL,
		Description: feedDescription,
		Language:    feedLanguage,
	}

	queues.Consume(func(batch *queues.MessageBatch) error {
		return handleBatch(batch, feedBucket, logsBucket, meta)
	})
}

// handleBatch は rss-queue から受け取ったイベントを feed.xml へ反映する。
//
// 既存 feed.xml を取得し、新着イベントとマージして 1 回の PUT で更新する。
// 処理できないメッセージはリカバーログとして R2 に保存してから ack する。
func handleBatch(
	batch *queues.MessageBatch,
	feedBucket *r2.Bucket,
	logsBucket *r2.Bucket,
	meta feed.Meta,
) error {
	existing, err := loadExistingItems(feedBucket, logsBucket)
	if err != nil {
		return err
	}

	var incoming []feed.Item
	var processed []*queues.Message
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

		pubDate := event.PublishedAt
		if pubDate.IsZero() {
			// published_at が無い場合はキュー受信時刻で補完する。
			pubDate = msg.Timestamp
		}
		incoming = append(incoming, feed.Item{
			Title:       event.Title,
			Link:        event.URL,
			GUID:        event.URL,
			PubDate:     pubDate,
			Description: event.Summary,
		})
		processed = append(processed, msg)
	}

	if len(incoming) == 0 {
		// 反映すべきイベントが無ければ書き込みを行わない。
		return nil
	}

	items := feed.Merge(existing, incoming, feed.DefaultItemLimit)
	document := feed.Build(items, meta, time.Now())
	if err := putFeed(feedBucket, document); err != nil {
		return err
	}

	for _, msg := range processed {
		msg.Ack()
	}
	shared.Log(shared.LogLevelInfo, workerName, "feed_updated", map[string]any{
		"added":     len(incoming),
		"total":     len(items),
		"duplicate": len(incoming) + len(existing) - len(items),
	})
	return nil
}

// loadExistingItems は R2 上に保持されている既存 feed.xml を読み出す。
//
// ファイルが存在しない場合は空の一覧を返す。
// XML が壊れている場合は内容を event-logs へ退避した上で空の一覧を返す
// （読者が壊れた XML を見る時間をゼロにするため）。
func loadExistingItems(feedBucket *r2.Bucket, logsBucket *r2.Bucket) ([]feed.Item, error) {
	object, err := feedBucket.Get(feedKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get %s: %w", feedKey, err)
	}
	if object == nil || object.Body == nil {
		shared.Log(shared.LogLevelInfo, workerName, "feed_created", nil)
		return nil, nil
	}

	data, err := io.ReadAll(object.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", feedKey, err)
	}
	document := string(data)

	items, err := feed.Parse(document)
	if err != nil {
		if backupErr := backupBrokenFeed(logsBucket, document); backupErr != nil {
			return nil, backupErr
		}
		shared.Log(shared.LogLevelError, workerName, "feed_broken_backed_up", map[string]any{
			"error": err.Error(),
		})
		return nil, nil
	}
	return items, nil
}

// backupBrokenFeed は壊れた feed.xml の内容を event-logs へ退避する。
func backupBrokenFeed(logsBucket *r2.Bucket, document string) error {
	key := fmt.Sprintf("logs/%s/feed-corrupt-%d.xml",
		time.Now().UTC().Format("2006/01/02"), time.Now().UTC().UnixNano())
	if _, err := logsBucket.Put(key, io.NopCloser(strings.NewReader(document)), &r2.PutOptions{
		HTTPMetadata: r2.HTTPMetadata{ContentType: "application/xml; charset=utf-8"},
	}); err != nil {
		return fmt.Errorf("failed to back up broken feed: %w", err)
	}
	return nil
}

// putFeed は生成した feed.xml を R2 へ保存する。
func putFeed(bucket *r2.Bucket, document string) error {
	if _, err := bucket.Put(feedKey, io.NopCloser(strings.NewReader(document)), &r2.PutOptions{
		HTTPMetadata: r2.HTTPMetadata{ContentType: "application/rss+xml; charset=utf-8"},
	}); err != nil {
		return fmt.Errorf("failed to put %s: %w", feedKey, err)
	}
	return nil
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
