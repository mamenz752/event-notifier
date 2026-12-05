# 実装計画: worker 3 種の機能実装

対象: `router` / `rss-publisher` / `discord-notifier` の 3 worker を実装し、
消息キュー経由のイベント配信パイプラインを成立させる。

決定事項は本ファイルに固定する。仕様を変えた場合は本ファイルと `AGENTS.md` を併せて更新すること。

---

## 1. 決定事項サマリ

| # | 論点 | 決定 |
| --- | --- | --- |
| 1 | 実装範囲 | router / rss-publisher / discord-notifier の 3 worker 全部 |
| 2 | 純ロジックの置き場所 | 各 worker 内のサブpackage（`route/`, `feed/`, `format/`） |
| 3 | テスト可能性 | サブpackage 分离により `go test ./route/` 等が linux/amd64 で green |
| 4 | 不正メッセージ | R2 にリカバーログ保存 → ack → バッチ正常終了（retry しない） |
| 5 | リカバーログ保存先 | 専用 private バケット `event-logs` |
| 6 | RSS フィード公開 | R2 公開バケット + r2.dev URL |
| 7 | キュー wire format | JSON 文字列を contentType `text` で送る |
| 8 | router 送信・ack | チャネル別 `SendBatch` + 成功チャネル分だけ ack |
| 9 | 重複排除 | RSS 側のみ（guid = URL）、Discord は重複許容 |
| 10 | feed.xml 更新 | 既存 XML をパースして items 抽出 → テンプレートで全体再生成 |
| 11 | メタデータ出所 | XML 本文 = Go 定数 / 環境依存 URL = `wrangler.toml` の `[vars]` |
| 12 | guid | URL（`isPermaLink="true"`） |
| 13 | 保持件数 | 100 件、新しい順 |
| 14 | RSS 競合 | 許容（last-write-wins）し AGENTS.md に明記 |
| 15 | Discord 本文 | `**title**` / Summary(最大 300 rune) / URL、2000 rune 以内 |
| 16 | Discord エラー | 2xx=ack / 429・5xx=`msg.Retry` / 4xx=リカバーログ→ack |
| 17 | Discord 対象 | 1 バッチ内全イベントを通知、consumer は 5/5 |
| 18 | Discord payload | `content` のみ |
| 19 | 投入手段 | `tools/dev-producer/`（開発専用 4 枚目、wrangler で完結） |
| 20 | shared 参照 | `replace` ディレクティブ（`=> ../../packages/shared`） |

### 実装に直結する技術的事実

- `github.com/syumai/workers/cmd/workers-assets-gen` は v0.36.0 で stub 化済み（実行すると exit 1）。
  正しくは `github.com/syumai/workers-go/cmd/workers-assets-gen`。
- `syscall/js.ValueOf` は Go 構造体を受け付けない（panic する）。
  `SendJSON(FeedEvent)` は不可。JSON 文字列にして `SendText` / `NewTextMessageSendRequest` を使う。
- js/wasm では Go 標準の `net/http` 既定トランスポートが動作しない。
  HTTP 送信は `workers-go/cloudflare/fetch` を使う（`fetch.RedirectModeFollow`）。
- `fetch.RedirectFollow` という定数は存在しない。正しくは `fetch.RedirectModeFollow`。
- workers-go v0.36.0 の R2 には条件付き書き込み（ETag/CAS）が無い。read-modify-write は last-write-wins。

---

## 2. アーキテクチャ

```
[tools/dev-producer]  ← HTTP POST / （開発専用・本番デプロイしない）
      │  JSON 文字列を text で produce
      ▼
  main-queue ──consume──▶ [router]
      │                      │ Type で振り分け（text body の JSON 文字列のまま）
      ├─ "rss"     ─────────▶ rss-queue
      ├─ "discord" ─────────▶ discord-queue
      └─ "all"     ─────────▶ 両方
                             │
        ┌────────────────────┴────────────────────┐
        ▼                                         ▼
 [rss-publisher]                          [discord-notifier]
   R2 rss-feeds/feed.xml                    Discord Webhook POST
   （public・r2.dev URL）                    （429・5xx は msg.Retry）

 共通: 不正メッセージ → R2 event-logs/logs/YYYY/MM/DD/<message-id>.json → ack
```

---

## 3. ファイル構成

```
packages/shared/
  event.go            ★ main.go からリネーム。JSON tag 修正 + Parse/Validate
  event_test.go       ★
  recovery.go         ★ リカバーログの型と R2 キー（純ロジック）
  recovery_test.go    ★
  log.go              ★ 1 イベント 1 行の構造化 JSON ログ出力
  log_test.go         ★
workers/router/
  main.go             ★ Consume / SendBatch / ack 粒度 / リカバーログ
  route/route.go      ★ 振り分け判定（純ロジック）
  route/route_test.go ★
workers/rss-publisher/
  main.go             ★ Consume / R2 read-modify-write / 退避
  feed/feed.go        ★ 既存パース・item 管理・XML 生成（純ロジック）
  feed/feed_test.go   ★
workers/discord-notifier/
  main.go             ★ Consume / fetch POST / retry 分岐
  format/format.go    ★ 通知本文の組み立てと切り詰め（純ロジック）
  format/format_test.go ★
tools/dev-producer/     ★ 新規（開発専用・本番デプロイしない）
  main.go / go.mod / wrangler.toml
docs/implementation-plan.md ★ 本ファイル
```

---

## 4. モジュール別仕様

### 4.1 `packages/shared`

```go
type FeedEvent struct {
    ID          string    `json:"id"`
    Type        EventType `json:"type"`
    Title       string    `json:"title"`
    URL         string    `json:"url"`
    Summary     string    `json:"summary,omitempty"`   // 旧 main.go の "summary.omitempty" は誤り
    PublishedAt time.Time `json:"published_at"`
}

func ParseEvent(body []byte) (FeedEvent, error)  // JSON パース + Validate
func (e FeedEvent) Validate() error
```

バリデーション規則:

- `type`: `rss` / `discord` / `all` のいずれか（それ以外は不正）
- `title`: 非空
- `url`: 非空かつ `http`/`https` の絶対 URL
- `id`: 任意
- `summary`: 任意
- `published_at`: 任意（ゼロ値はキュー受信時刻で補完する）

### 4.2 `workers/router`

- `route.Targets(EventType) []Target` で振り分け先を決定（`all` → `[rss, discord]`、未知の型 → `nil`）
- チャネル別に `SendBatch`。成功したチャネルに属するメッセージだけ `msg.Ack()`
- 不正メッセージはリカバーログを保存して `msg.Ack()`、`return nil` でバッチを正常終了
- 送信失敗時は `return err`（Cloudflare 側の再試行に回す。ack 済みのメッセージは再投递されない）

### 4.3 `workers/rss-publisher`

- 既存 `feed.xml` を取得 → `feed.Parse` で items 抽出 → 新規イベントと `feed.Merge`（重複排除・新しい順・上限 100 件）→ `feed.Build` で再生成 → PUT
- `feed.xml` が存在しない場合は新規生成
- 既存 XML が壊れている場合は内容を `event-logs` へ退避してから新規生成
- R2 PUT の ContentType は `application/rss+xml; charset=utf-8`

### 4.4 `workers/discord-notifier`

- `format.Notification(ev)` で本文を生成（`**title**` / Summary / URL、2000 rune 以内）
- `fetch.NewClient().HTTPClient(fetch.RedirectModeFollow)` で POST
- 2xx → ack / 429 → `retry_after` 付き `msg.Retry` / 5xx・通信エラー → `msg.Retry` / 4xx → リカバーログ→ack
- バッチは常に `return nil`（バッチ全体の再試行を発生させない）

### 4.5 `tools/dev-producer`

- `POST /` で受け取った本文をそのまま text メッセージとして `main-queue` へ produce
- 不正な JSON もそのまま投入できる（リカバーログ経路のテスト用）
- 本番デプロイしない

---

## 5. `wrangler.toml` 最終形

| worker | 追加・変更 |
| --- | --- |
| 共通 | `[build].command` を `github.com/syumai/workers-go/cmd/workers-assets-gen` へ修正 |
| router | `[[r2_buckets]] LOGS_BUCKET = event-logs` 追加。consumer は既存（10/5） |
| rss-publisher | consumer に `max_batch_size = 10` / `max_batch_timeout = 5`、`LOGS_BUCKET`、`[vars] FEED_URL` を追加 |
| discord-notifier | consumer を `max_batch_size = 5` / `max_batch_timeout = 5` に変更、`LOGS_BUCKET` を追加 |
| tools/dev-producer | 新規。`[[queues.producers]] main-queue / MAIN_QUEUE` |

`max_retries` / `dead_letter_queue` は設定しない（自前でリカバーログと `msg.Retry` を使うため）。

---

## 6. 実装順序

| Phase | 内容 | 完了条件 |
| --- | --- | --- |
| 0 | `packages/shared` リファクタ、各 `go.mod` 整理、ビルドコマンド修正 | `go test ./packages/...` green、各 worker の wasm build 成功 |
| 1 | `workers/router` | `go test ./route/` green |
| 2 | `workers/rss-publisher` | `go test ./feed/` green |
| 3 | `workers/discord-notifier` | `go test ./format/` green |
| 4 | `tools/dev-producer` | `npm run dev` で 4 worker 起動、curl 投入で main-queue へ到達 |
| 5 | インフラ作成（`event-logs` バケット、`rss-feeds` の public 化、`FEED_URL` 設定） | r2.dev で `feed.xml` が取得できる |
| 6 | ローカル E2E 検証 | router → rss-queue → feed.xml / discord-queue → Discord 通知を確認 |
| 7 | `AGENTS.md` 更新 | 構成・wire format・決定事項・投入手順・制約を反映 |

---

## 7. 検証コマンド

```sh
go test ./packages/...
(cd workers/router && go test ./route/)
(cd workers/rss-publisher && go test ./feed/)
(cd workers/discord-notifier && go test ./format/)

(cd workers/<name> && GOOS=js GOARCH=wasm go build ./...)

npx wrangler dev -c workers/router/wrangler.toml \
                 -c workers/rss-publisher/wrangler.toml \
                 -c workers/discord-notifier/wrangler.toml \
                 -c tools/dev-producer/wrangler.toml \
                 --persist-to .wrangler/state
curl -X POST http://localhost:8787/ -H 'Content-Type: application/json' -d '{...}'
```

---

## 8. 既知の制約

1. **R2 の read-modify-write は CAS 非対応** → 同一キューへバッチが同時到着すると数件の item が脱落しうる（last-write-wins）。
2. **Discord は重複通知の可能性あり** → Webhook に冪等キーが無く、状態なしで排除できない。at-least-once を明示的に受け入れる。
3. **Queues は `wrangler dev --remote` 非対応** → ローカル検証はローカル限定。ローカル Queue はインメモリ・DLQ 非対応・consumer concurrency 非対応。
4. **`go.work` は `.gitignore` 対象** → clone 後は `go work init ./packages/shared ./workers/router ./workers/rss-publisher ./workers/discord-notifier ./tools/dev-producer`。各 `go.mod` に `replace` を入れるためワークスペースなしでもビルド可能。
5. **ローカル Queue は同一 dev インスタンス内のみ共有** → 4 worker を 1 コマンドで起動する（`npm run dev`）。
