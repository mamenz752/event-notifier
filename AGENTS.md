# AGENTS.md

このリポジトリで作業する AI エージェントおよび開発者向けのガイド。
仕様・構成を変更した場合は、本ファイルも併せて更新すること。

## プロジェクト概要

X / Qiita / Zenn 等の新着情報（イベント）を Cloudflare Queues で受け取り、次の2つのチャネルへ配信するイベント駆動型通知システム。

- **RSS 配信** — R2 バケット上の単一 `feed.xml` にイベントを追記し、RSS リーダーから購読可能にする
- **Discord 通知** — Incoming Webhook 経由で新着情報をチャンネルへ通知する

実装はすべて Go。Wasm へコンパイルして Cloudflare Workers 上で動作する（syumai/workers-go）。

## アーキテクチャ

```text
[収集 worker（未実装・今後追加予定）]
      │  X / Qiita / Zenn 等の新着を収集し、FeedEvent を JSON で main-queue へ produce
      ▼
 main-queue
      │ consume（max_batch_size: 10 / max_batch_timeout: 5）
      ▼
 router worker ── FeedEvent.Type で振り分け
      ├─ "rss"      → rss-queue ──→ rss-publisher ──→ R2 "rss-feeds" の feed.xml を更新
      ├─ "discord"  → discord-queue ──→ discord-notifier ──→ Discord Webhook へ POST
      └─ "all"      → 両方のキューへ同一イベントを複製配送
```

- main-queue への Producer（収集 worker）は未実装。外部から投入される前提で各 worker を実装すること。
- 3 worker いずれも Queue コンシューマ専用（HTTP ハンドラを持たない）。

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

## ディレクトリ構成

| パス | 役割 |
| --- | --- |
| `workers/router/` | main-queue を consume し、`FeedEvent.Type` に応じて rss-queue / discord-queue へ produce |
| `workers/rss-publisher/` | rss-queue を consume し、R2 バケット `rss-feeds` の `feed.xml` を更新 |
| `workers/discord-notifier/` | discord-queue を consume し、Discord Webhook へ通知 |
| `packages/shared/` | 共通型（`FeedEvent`, `EventType`）。全 worker から import される |
| `go.work` | Go ワークスペース定義（※ `.gitignore` 対象。詳細は後述） |

モジュールパス: `github.com/mamenz752/event-notifier/{packages/shared, workers/*}`

## 技術スタック

- Go 1.24.0（asdf 管理: `.tool-versions`）
- Cloudflare Workers / Queues / R2
- [syumai/workers-go](https://github.com/syumai/workers-go) v0.36.0 — ハンドラ・バインディング（`cloudflare/queues`, `cloudflare/r2` 等）
- syumai/workers v0.36.0 — ビルドツール `cmd/workers-assets-gen` の提供元
- wrangler v4（`package.json`）

## 開発コマンド

### 開発サーバー起動

```sh
npm run dev    # 3 worker を同時起動
```

個別起動:

```sh
npx wrangler dev -c workers/router/wrangler.toml
npx wrangler dev -c workers/rss-publisher/wrangler.toml
npx wrangler dev -c workers/discord-notifier/wrangler.toml
```

### ビルド

`wrangler dev` / `wrangler deploy` 実行時に `wrangler.toml` の `[build]` コマンドが自動実行される:

```sh
go run github.com/syumai/workers/cmd/workers-assets-gen -mode=go \
  && GOOS=js GOARCH=wasm go build -o ./build/app.wasm .
```

- `build/` 配下（`worker.mjs` 含む）と `*.wasm` は生成物。直接編集・コミット禁止（`.gitignore` 済み）。
- worker 本体は `GOOS=js GOARCH=wasm` でのみビルド可能（`syscall/js` 依存のため、通常の `go build` の対象外）。

### 単体テスト

```sh
go test ./packages/...
```

- テスト対象は Wasm に依存しない純 Go ロジック（shared パッケージ等）のみ。
- worker 本体はテストを書かず、`npm run dev`（wrangler dev）で手動動作確認する。

### go.work の再生成（新規クローン時）

`go.work` は `.gitignore` に含まれるため、クローン直後は以下で再生成する:

```sh
go work init ./packages/shared ./workers/router ./workers/rss-publisher ./workers/discord-notifier
```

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

- メッセージ本文の取り出しは `msg.BytesBody()` / `msg.StringBody()`。
- バインディングは wrangler.toml の binding 名（環境変数名）で取得する:

| worker | 種別 | binding / 変数名 | 用途 |
| --- | --- | --- | --- |
| router | Queue producer | `RSS_QUEUE` | rss-queue へ送信（`queues.NewProducer("RSS_QUEUE")`） |
| router | Queue producer | `DISCORD_QUEUE` | discord-queue へ送信（`queues.NewProducer("DISCORD_QUEUE")`） |
| rss-publisher | R2 bucket | `RSS_BUCKET` | バケット `rss-feeds`（`r2.NewBucket("RSS_BUCKET")`） |
| discord-notifier | secret | `DISCORD_WEBHOOK_URL` | Discord Webhook URL（`cloudflare.Getenv`） |

- Consumer が error を返すとバッチ全体が再試行される。メッセージ単位の制御は `msg.Ack()` / `msg.Retry()`、バッチ単位は `batch.AckAll()` / `batch.RetryAll()`。
- Cloudflare Queues は at-least-once 配信。再配信・並行実行を考慮した冪等設計にすること（Discord の重複通知、feed.xml の二重追記・競合を避ける）。

### router

- `FeedEvent.Type` で振り分け: `rss` → RSS_QUEUE のみ / `discord` → DISCORD_QUEUE のみ / `all` → 両方のキューへ同一イベントを複製して送信。
- メッセージは `shared.FeedEvent` を JSON シリアライズして produce する。

### rss-publisher

- R2 バケット `rss-feeds` 直下の単一 `feed.xml` を更新する（RSS 2.0 形式）。
- 既存の `feed.xml` を取得 → 新イベントを `<item>` として追記 → 再 PUT で更新する。
- バッチ内の複数イベントはまとめて1回の更新にしてよい。

### discord-notifier

- Incoming Webhook 方式。`DISCORD_WEBHOOK_URL` のエンドポイントへ、イベントのタイトルと URL を含むシンプルなテキストを POST する。現時点で埋め込み等のリッチ表示は不要。
- wrangler.toml に `max_retries` / `dead_letter_queue` は未設定。失敗時の扱いを変える場合は wrangler.toml の見直しも併せて行うこと。

### packages/shared

- `FeedEvent` はキュー間メッセージの共通スキーマ。全 worker が依存するため、変更時は影響範囲を確認すること。
- **既知のバグ**: `packages/shared/main.go` の JSON タグ `json:"summary.omitempty"` は誤り。実装時に `json:"summary,omitempty"` へ修正すること。
- このパッケージは `package shared`（ライブラリ）。`package main` が必要なのは worker 側のみ。ファイル名 `main.go` はリネーム（例: `event.go`）してもよい。

### コーディング規約

- gofmt / goimports で整形する。
- コメント・ドキュメントは日本語で記述する。
- 実装ファイル追加・import 変更後は対象モジュールで `go mod tidy` を実行する（現在 go.mod の依存が `// indirect` になっているのは未実装のため）。

## シークレット管理

| worker | 変数 | 用途 |
| --- | --- | --- |
| discord-notifier | `DISCORD_WEBHOOK_URL` | Discord Incoming Webhook URL |

- リモート: `npx wrangler secret put DISCORD_WEBHOOK_URL -c workers/discord-notifier/wrangler.toml`
- ローカル: `workers/discord-notifier/.dev.vars` に `DISCORD_WEBHOOK_URL=...` を記述（`.dev.vars` は `.gitignore` 済み）。
- router / rss-publisher にシークレットは不要。

## デプロイ

現時点は手動 `wrangler deploy`。運用に慣れたら GitHub Actions による CI/CD へ移行する予定（移行時は本セクションを更新すること）。

```sh
# 初回のみ: インフラ作成
npx wrangler queues create main-queue
npx wrangler queues create rss-queue
npx wrangler queues create discord-queue
npx wrangler r2 bucket create rss-feeds

# worker デプロイ
npx wrangler deploy -c workers/router/wrangler.toml
npx wrangler deploy -c workers/rss-publisher/wrangler.toml
npx wrangler deploy -c workers/discord-notifier/wrangler.toml
```

## 今後の予定・未実装

- **収集 worker** — X / Qiita / Zenn 等から新着を収集し main-queue へ produce する worker を追加予定。追加時はアーキテクチャ図・ディレクトリ構成を更新すること。
- **CI/CD** — GitHub Actions によるデプロイ自動化を検討中。
- **ローカルでの Queue 動作確認手順** — `wrangler dev` でのメッセージ投入方法（ローカルモードか `--remote` か）は実装時に検証し、手順を本ファイルへ追記すること。
