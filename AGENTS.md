# AGENTS.md

このリポジトリで作業する AI エージェントおよび開発者向けのガイド。
仕様・構成を変更した場合は、本ファイルも併せて更新すること。

設計の決定事項と実装計画は [`docs/implementation-plan.md`](docs/implementation-plan.md) に記録している。
仕様変更時は両方を更新すること。

## プロジェクト概要

X / Qiita / Zenn 等の新着情報（イベント）を Cloudflare Queues で受け取り、次の2つのチャネルへ配信するイベント駆動型通知システム。

- **RSS 配信** — R2 バケット上の単一 `feed.xml` にイベントを追記し、RSS リーダーから購読可能にする
- **Discord 通知** — Incoming Webhook 経由で新着情報をチャンネルへ通知する

実装はすべて Go。Wasm へコンパイルして Cloudflare Workers 上で動作する（syumai/workers-go）。

## アーキテクチャ

```text
[tools/dev-producer（開発専用・本番デプロイしない）]
      │  HTTP POST /main を受け、FeedEvent を JSON 文字列で main-queue へ produce
      ▼
 main-queue
      │ consume（max_batch_size: 10 / max_batch_timeout: 5）
      ▼
 router worker ── FeedEvent.Type で振り分け
      ├─ "rss"      → rss-queue ──→ rss-publisher ──→ R2 "rss-feeds" の feed.xml を更新
      ├─ "discord"  → discord-queue ──→ discord-notifier ──→ Discord Webhook へ POST
      └─ "all"      → 両方のキューへ同一イベントを複製配送

 共通: 処理できなかったメッセージは R2 "event-logs" へ JSON で保存してから ack
       （logs/YYYY/MM/DD/<message-id>.json）
```

- main-queue への Producer（収集 worker）は未実装。外部から投入される前提で各 worker を実装すること。
- 3 worker いずれも Queue コンシューマ専用（HTTP ハンドラを持たない）。
- `tools/dev-producer` はローカル検証専用。HTTP を受け付けるのは primary worker のみのため、
  `wrangler dev` では **先頭に指定する**（後述）。

### メッセージ形式（FeedEvent）

キュー間はすべて `packages/shared` の `FeedEvent` を JSON 化したものを受け渡す。

```json
{
  "id": "一意なID",
  "type": "rss | discord | all",
  "title": "イベントタイトル",
  "url": "関連URL",
  "summary": "概要（省略可）",
  "published_at": "2026-01-01T00:00:00Z"
}
```

`type` は router の振り分け先を決定する。

**Wire format の規約**: メッセージ本文は **JSON 文字列**を contentType `text` で送出する
（`queues.Producer.SendText` / `queues.NewTextMessageSendRequest`）。
消費側は `msg.StringBody()` で取得して `shared.ParseEvent` に渡す。

- `syscall/js.ValueOf` は Go 構造体を受け付けない（panic する）ため、`SendJSON(FeedEvent)` は使用できない。
- contentType `json` で送ると消費側の `msg.Body` は JS オブジェクトとなり、workers-go v0.36.0 には
  JSON を取り出すアクセサがないため使用しない。
- 将来 producer worker を追加する際も本規約に従うこと。

## ディレクトリ構成

| パス | 役割 |
| --- | --- |
| `workers/router/` | main-queue を consume し、`FeedEvent.Type` に応じて rss-queue / discord-queue へ produce |
| `workers/router/route/` | 振り分け判定の純ロジック（`Targets`）。Wasm 非依存で単体テスト可 |
| `workers/rss-publisher/` | rss-queue を consume し、R2 バケット `rss-feeds` の `feed.xml` を更新 |
| `workers/rss-publisher/feed/` | feed.xml のパース・item 管理・XML 生成の純ロジック。Wasm 非依存で単体テスト可 |
| `workers/discord-notifier/` | discord-queue を consume し、Discord Webhook へ通知 |
| `workers/discord-notifier/format/` | 通知本文の組み立てと切り詰めの純ロジック。Wasm 非依存で単体テスト可 |
| `packages/shared/` | 共通型（`FeedEvent`, `EventType`, `RecoveryLog`）。全 worker から import される |
| `tools/dev-producer/` | 開発専用 producer。HTTP で受け取ったイベントを main-queue 等へ投入する。**本番デプロイしない** |
| `docs/implementation-plan.md` | 設計の決定事項と実装計画 |
| `go.work` | Go ワークスペース定義（※ `.gitignore` 対象。詳細は後述） |

モジュールパス: `github.com/mamenz752/event-notifier/{packages/shared, workers/*, tools/*}`

### 純ロジックと Wasm I/O の分離

worker は「Wasm に依存する I/O 層（`package main`）」と「Wasm に依存しない純ロジック（サブpackage）」に分離する。

- `syscall/js` を import する package は linux/amd64 でビルドできない（`build constraints exclude all Go files`）。
  そのため純ロジックを別 package に置かないと `go test` が実行できない。
- 各 worker の `main.go` は R2 読み書き・HTTP 送信・ack/retry のみを担当する。

## 技術スタック

- Go 1.24.0（asdf 管理: `.tool-versions`）
- Cloudflare Workers / Queues / R2
- [syumai/workers-go](https://github.com/syumai/workers-go) v0.36.0 — ハンドラ・バインディング（`cloudflare/queues`, `cloudflare/r2`, `cloudflare/fetch` 等）
- wrangler v4（`package.json`）

## 開発コマンド

### 開発サーバー起動

```sh
npm run dev    # 4 worker を同一 dev インスタンスで起動（http://localhost:8787）
```

- **必ずリポジトリルートから実行すること。** wrangler の custom build の作業ディレクトリは
  `[build].cwd`（未指定なら起動ディレクトリ）基準であり、config のディレクトリではない。
- `-c` の先頭が primary worker となり、**HTTP を受け付けるのは primary worker のみ**。
  よって `tools/dev-producer` を先頭に指定している。
- ローカル Queue は同一 dev インスタンス内でのみ共有される（プロセス間では共有不可）。
- ローカル Queue はインメモリであり、DLQ と consumer concurrency は未対応。
- Queues は `wrangler dev --remote` に非対応（検証は必ずローカルで行う）。

個別起動（キューが共有できないため単体の動作確認用）:

```sh
npx wrangler dev -c workers/router/wrangler.toml
npx wrangler dev -c workers/rss-publisher/wrangler.toml
npx wrangler dev -c workers/discord-notifier/wrangler.toml
```

### ビルド

`wrangler dev` / `wrangler deploy` 実行時に `wrangler.toml` の `[build]` コマンドが自動実行される:

```sh
go run github.com/syumai/workers-go/cmd/workers-assets-gen -mode=go \
  && GOOS=js GOARCH=wasm go build -o ./build/app.wasm .
```

- `github.com/syumai/workers` （旧パッケージ）の `workers-assets-gen` は v0.36.0 で stub 化済みで実行できない。
  **`github.com/syumai/workers-go/cmd/workers-assets-gen` を使用すること。**
- `build/` 配下（`worker.mjs` 含む）と `*.wasm` は生成物。直接編集・コミット禁止（`.gitignore` 済み）。
- worker 本体は `GOOS=js GOARCH=wasm` でのみビルド可能（`syscall/js` 依存のため、通常の `go build` の対象外）。
- 手動ビルド確認:

```sh
(cd workers/router && GOOS=js GOARCH=wasm go build ./...)
```

### 単体テスト

```sh
go test ./packages/shared/...
go test ./workers/router/route/...
go test ./workers/rss-publisher/feed/...
go test ./workers/discord-notifier/format/...
```

- テスト対象は Wasm に依存しない純ロジックのみ。
- **ワークスペースモードでは `go test ./packages/...` や `go test ./...` は失敗する。**
  `...` の前置ディレクトリが module root である必要があるため、`./packages/shared/...` のように
  module ディレクトリから指定すること。
- worker の `main.go`（Wasm I/O 層）はテストを持たない。`npm run dev` で手動動作確認する。

### go.work の再生成（新規クローン時）

`go.work` は `.gitignore` に含まれるため、クローン直後は以下で再生成する:

```sh
go work init ./packages/shared ./workers/router ./workers/rss-publisher ./workers/discord-notifier ./tools/dev-producer
```

各 worker の `go.mod` には `packages/shared` への `replace` ディレクティブを入れてあるため、
ワークスペースなしでもビルド可能。

## 実装ガイドライン

### worker 実装（共通）

- エントリポイントは `package main`。コンシューマ登録は、コンシューマ専用 worker 向けのブロッキング `queues.Consume` を使う:

```go
import "github.com/syumai/workers-go/cloudflare/queues"

func main() {
	queues.Consume(func(batch *queues.MessageBatch) error {
		for _, msg := range batch.Messages {
			// メッセージ処理
		}
		return nil
	})
}
```

- メッセージ本文の取り出しは `msg.StringBody()`（本プロジェクトは text body のみ）。
- バインディングは wrangler.toml の binding 名（環境変数名）で取得する。
  **取得に失敗した場合は `log.Fatal` で即終了する**（fail fast。bindings の欠落はデプロイ設定ミスであり、
  部分的に壊れた状態で本番を稼働させない）。
- Consumer が error を返すと**バッチ全体が再試行**される。メッセージ単位の制御は `msg.Ack()` / `msg.Retry()`。
  Cloudflare Queues では **最初に呼んだ方（ack / retry）が優先**され、個別 ack/retry は
  `batch.AckAll()` / `batch.RetryAll()` より優先される。
- Cloudflare Queues は at-least-once 配信。再配信・並行実行を考慮した冪等設計にすること。

### router

- `FeedEvent.Type` で振り分け: `rss` → RSS_QUEUE のみ / `discord` → DISCORD_QUEUE のみ / `all` → 両方のキューへ同一イベントを複製して送信。
- 振り分け先は `route.Targets()` が決定する（純ロジック、単体テストあり）。
- 送信はチャネル別に `SendBatch` で行う。**成功したチャネルのみを配送済みとみなす**。
- **ack は振り分け先すべてが配送済みになったメッセージのみ**行う。
  `all` のイベントで片方だけ成功した場合は ack せずエラーを返し、Cloudflare 側の再試行に回す
  （通知の取りこぼしは重複より避ける）。
- 処理できないメッセージ（JSON パース失敗・バリデーション失敗・未知の type）は
  `event-logs` へリカバーログを保存して `msg.Ack()` し、バッチは `return nil` で正常終了させる。
  再試行し続けないことでキューの詰まりを防ぐ。

### rss-publisher

- R2 バケット `rss-feeds` 直下の単一 `feed.xml` を更新する（RSS 2.0 形式）。
- 既存の `feed.xml` を取得 → `feed.Parse` で item 一覧を抽出 → 新規イベントと `feed.Merge` で
  マージ（guid = URL で重複排除・新しい順・上限 100 件）→ `feed.Build` で XML 全体を再生成 → 再 PUT。
- **重複排除のキーは URL**。RSS の `<guid isPermaLink="true">` にも URL を使う。
- item の `pubDate` は `published_at` を使い、ゼロ値の場合はキュー受信時刻で補完する。
- 既存 XML が壊れている場合は内容を `event-logs` へ退避してから新規生成する。
- チャネルのメタデータ（title / description / language）は **Go 定数**、
  フィード自身の URL（`FEED_URL` / r2.dev の URL）は **wrangler.toml の `[vars]`**。
- R2 の read-modify-write は CAS に対応していないため、同一キューへバッチが同時到着すると
  数件の item が脱落しうる（last-write-wins）。将来 Durable Object 化の候補。

### discord-notifier

- Incoming Webhook 方式。`DISCORD_WEBHOOK_URL` のエンドポイントへ
  `**{title}**` / Summary / URL を含むシンプルなテキストを POST する。埋め込み等のリッチ表示は不要。
- payload は `{"content": "..."}` のみ。
- 通知本文は `format.Notification()` が組み立てる。Summary は最大 300 文字、
  Discord の content 上限（2000 文字）を超える場合は Summary → タイトルの順に削る。
- **js/wasm では Go 標準の `net/http` 既定トランスポートが動作しない。**
  `github.com/syumai/workers-go/cloudflare/fetch` を使う
  （`fetch.NewClient().HTTPClient(fetch.RedirectModeFollow)`。定数は `RedirectModeFollow`）。
- 応答別の扱い:
  - 2xx → `msg.Ack()`
  - 429 → Discord の `retry_after` を尊重して `msg.Retry(queues.WithRetryDelay(...))`
  - 5xx / 通信エラー → 指数バックオフで `msg.Retry(...)`
  - その他の 4xx → 恒久失敗。`event-logs` へリカバーログを保存して `msg.Ack()`
- バッチは常に `return nil` で終了させ、バッチ全体の再試行を発生させない。
- Discord の Webhook には冪等キーが無いため、**重複通知は稀に起こりうる**（at-least-once）。
  RSS 側のみ重複排除を行う。

### packages/shared

- `FeedEvent` はキュー間メッセージの共通スキーマ。全 worker が依存するため、変更時は影響範囲を確認すること。
- ファイル名は `event.go`（`main.go` からリネーム済み）。
- 提供物:
  - `FeedEvent` / `EventType` — 共通スキーマ
  - `ParseEvent(body []byte) (FeedEvent, error)` — JSON パース + バリデーション
  - `MarshalEvent(event FeedEvent) ([]byte, error)` — JSON シリアライズ
  - `RecoveryLog` — 不正メッセージの記録（`NewRecoveryLog` / `Key()`）
  - `Log(level, worker, message, fields)` — 1 イベント 1 行の構造化 JSON ログ出力
- バリデーション規則: `type`（既知値）/ `title`（非空）/ `url`（非空かつ http/https の絶対 URL）が必須。
  `id` / `summary` / `published_at` は任意。
- このパッケージは `package shared`（ライブラリ）。Wasm に依存してはならない
  （`packages/shared` 配下で `go test` が通ること）。`package main` が必要なのは worker 側のみ。

### コーディング規約

- gofmt / goimports で整形する。
- コメント・ドキュメントは日本語で記述する。
- 実装ファイル追加・import 変更後は対象モジュールで `go mod tidy` を実行する。
- `go.mod` には `github.com/syumai/workers-go` を **直接依存**として記載する（`// indirect` にしない）。

## シークレット管理

| worker | 変数 | 用途 |
| --- | --- | --- |
| discord-notifier | `DISCORD_WEBHOOK_URL` | Discord Incoming Webhook URL |

- リモート: `npx wrangler secret put DISCORD_WEBHOOK_URL -c workers/discord-notifier/wrangler.toml`
- ローカル: `workers/discord-notifier/.dev.vars` に `DISCORD_WEBHOOK_URL=...` を記述（`.dev.vars` は `.gitignore` 済み）。
- router / rss-publisher にシークレットは不要。

## R2 バケット

| バケット | 公開 | 用途 |
| --- | --- | --- |
| `rss-feeds` | **public** | `feed.xml` を保持。RSS リーダーから r2.dev URL で購読する |
| `event-logs` | private | 処理できなかったメッセージのリカバーログを保持 |

- `rss-feeds` を public にするため、リカバーログは**必ず別バケット**に保存する。
- r2.dev の URL はアカウント固有（`https://pub-<hash>.r2.dev`）なので、
  `workers/rss-publisher/wrangler.toml` の `FEED_URL` を実際の URL へ差し替えること。

## ローカルでの動作確認手順

```sh
# 1) 4 worker を起動（リポジトリルートで実行）
npm run dev

# 2) 別ターミナルからテストイベントを投入
curl -X POST http://localhost:8787/main \
  -H 'Content-Type: application/json' \
  -d '{"id":"evt-001","type":"all","title":"サンプル記事","url":"https://example.com/a","summary":"要約","published_at":"2026-12-06T00:00:00Z"}'

# 3) ログ確認（router / rss-publisher / discord-notifier の出力が混在する）
# 4) 生成された feed.xml の確認
curl http://localhost:8787/cdn-cgi/local/explorer/api/r2/buckets/rss-feeds/objects/feed.xml
```

- 投入先はパスで選択する: `POST /main` → main-queue / `POST /rss` → rss-queue / `POST /discord` → discord-queue。
- 不正な JSON を投入すると、不正メッセージのリカバーログ経路も確認できる。
- ローカル R2 の中身は Local Explorer API（`/cdn-cgi/local/explorer/api`）で確認する。
- `--persist-to .wrangler/state` を付けると R2 の内容が永続化される。

## デプロイ

現時点は手動 `wrangler deploy`。運用に慣れたら GitHub Actions による CI/CD へ移行する予定（移行時は本セクションを更新すること）。

```sh
# 初回のみ: インフラ作成
npx wrangler queues create main-queue
npx wrangler queues create rss-queue
npx wrangler queues create discord-queue
npx wrangler r2 bucket create rss-feeds
npx wrangler r2 bucket create event-logs

# rss-feeds を public にして r2.dev の URL を有効化
npx wrangler r2 bucket public rss-feeds
# → 発行された https://pub-<hash>.r2.dev/feed.xml を
#   workers/rss-publisher/wrangler.toml の FEED_URL に設定する

# worker デプロイ（リポジトリルートから実行）
npx wrangler deploy -c workers/router/wrangler.toml
npx wrangler deploy -c workers/rss-publisher/wrangler.toml
npx wrangler deploy -c workers/discord-notifier/wrangler.toml
```

- `tools/dev-producer` は**デプロイしない**。
- `max_retries` / `dead_letter_queue` は未設定（既定値）。自前でリカバーログと `msg.Retry` するため現時点では不要。

## 今後の予定・未実装

- **収集 worker** — X / Qiita / Zenn 等から新着を収集し main-queue へ produce する worker を追加予定。
  追加時はアーキテクチャ図・ディレクトリ構成を更新すること。wire format（JSON 文字列を text で送出）に従うこと。
- **CI/CD** — GitHub Actions によるデプロイ自動化を検討中。
- **RSS の配信競合** — R2 の CAS 非対応による lost update の解消（Durable Object 化など）。
- **Discord の重複通知** — 冪等キーの無い Webhook に対する重複排除/state 管理。
