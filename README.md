# Uzura

[![CI](https://github.com/nyasuto/uzura/actions/workflows/ci.yml/badge.svg)](https://github.com/nyasuto/uzura/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/nyasuto/uzura/branch/main/graph/badge.svg)](https://codecov.io/gh/nyasuto/uzura)

**pure Go で組み込める、トークン効率の良い抽出エンジン。リンクとフォームで行動できる。**

AI エージェント向けのミニマルなヘッドレスブラウザです。レンダリング（CSS、画像、レイアウト、GPU）はせず、HTML から DOM を作り、必要な内容だけを短く取り出します。リンク移動、入力、送信、Cookie は、ページの script を動かさなくても使えます。script は、必要なときだけ指定して実行します。

入口は Go のパッケージ、MCP、CLI、CDP の 4 つです。

MCP（Model Context Protocol）サーバー内蔵で Claude Code / Claude Desktop からそのまま使えます。CDP 互換のため、Puppeteer / chromedp からの接続にも対応。

## 特徴

- **Pure Go** — cgo 不使用、`go build` でシングルバイナリを生成
- **Go に組み込める** — `go get` だけで、ブラウザを別に用意せずに使える
- **MCP サーバー内蔵** — Claude Code / Claude Desktop からブラウズ・クエリ・操作が可能
- **CDP 互換** — Puppeteer、Playwright、chromedp から接続可能
- **高速** — 100KB HTML を ~0.8ms でパース
- **軽量** — レンダリングエンジンを持たないため、メモリ使用量が極めて少ない
- **AI 最適化出力** — Markdown（LLM フィード用）とセマンティックツリー（構造化ページ理解）
- **静的が既定** — ページの script は指定したときだけ実行。リンクとフォームは script なしで動作
- **JavaScript 実行** — goja による ES6 対応の JS エンジン内蔵
- **ネットワークインターセプト** — リクエスト/レスポンスの監視・書き換え
- **マルチタブ** — 複数ページの並行操作、Cookie はページごとに分離（MCP の `page_id`）

## 実サイト互換性（30サイトテスト、2026-04-05 時点）

| カテゴリ | サイト数 | 成功率 | 備考 |
|----------|----------|--------|------|
| 日本語サイト | 10 | 88% | 食べログ、SUUMO、NHK等 |
| 英語テックサイト | 10 | 82% | GitHub、Go、Rust、HN等 |
| SPA (SSR/SSG) | 5 | 96% | React、Vue、Svelte、Vercel等 |
| 大規模・複雑 | 5 | 32% | Wikipedia は完全対応、ボット検知サイトは未対応 |
| **全体** | **30** | **75%** | |

テスト種別では browse text / semantic_tree が最も安定（各90%）。詳細は [テスト結果](docs/site-compat/2026-04-05.md) を参照。その後の改善は反映していません。

## インストール

### バイナリ（GitHub Releases）

[Releases](https://github.com/nyasuto/uzura/releases) からプラットフォームに合ったバイナリをダウンロード。

対応プラットフォーム: linux/amd64, linux/arm64, darwin/amd64, darwin/arm64

### ソースから

```bash
go install github.com/nyasuto/uzura/cmd/uzura@latest
```

## 使い方

### MCP サーバー（Claude Code / Claude Desktop 統合）

```bash
# stdio モードで MCP サーバーを起動
uzura mcp
```

Claude Code の `.mcp.json` または Claude Desktop の `claude_desktop_config.json` に追加:

```json
{
  "mcpServers": {
    "uzura": {
      "command": "uzura",
      "args": ["mcp"]
    }
  }
}
```

利用可能なツール:

| ツール | 説明 | 入力例 |
|--------|------|--------|
| `browse` | URL を開いてコンテンツ取得。`page_id` を返す | `url`, `format` (text/html/json/markdown), `max_length`, `reload` |
| `semantic_tree` | ページの構造化表現を取得 | `page_id`, `max_depth` |
| `query` | 要素を検索し、テキストや属性を返す | `page_id`, `selector`, `attribute`, `html`, `limit`, `offset` |
| `evaluate` | 渡した JavaScript をページ上で実行。結果のオブジェクトは JSON で返す | `page_id`, `script`, `format` (result/markdown) |
| `interact` | 要素のクリック・フォーム入力・フォーム送信 | `page_id`, `selector`, `action` (click/fill/submit), `value` |
| `close_page` | 保持しているページを閉じて、Cookie を破棄 | `page_id` |

`browse` の text は、ブロックごとに 1 行、表のセルはタブ区切りで返します（`<pre>` の中はそのまま）。複数行になるセルは、続けずに別の行にします。選択欄は `[select: 東京都 (48 options)]` のように、選択中の項目と件数だけにします。選択肢の一覧は、`query` に `selector: select[name="pref"] option` と `attribute: value` を渡すと取れます。markdown は本文だけを取り出すので、選択欄が省かれることがあります。

`close_page` 以外は、`page_id` の代わりに `url` と `js`（既定は `false`）でもページを指定できます。

`query` と `interact` の `selector` には、CSS セレクターのほか、同じページの `semantic_tree` が返す NodeID を `node:12` の形で指定できます（`[link#12]` なら `node:12`）。

`query` は各要素の `text` と、`attribute` で指定した属性の `value` を返します。`outerHTML` は `html: true` のときだけ付けます。`text` は `browse` と同じく画面に出る文字で、隠れた文字しかない要素だけは、その文字を返します。1 件も一致しないときは、`hint` で、セレクターの部分ごとの件数か、ページにある要素を知らせます。

```json
{"total":0,"returned":0,"offset":0,"results":[],"hint":"matches of each part alone: `section` 30, `h2` 30, `a` 100 (such as `div.Box > div.Box-body > span.f1 > a.Link--primary`)"}
```

クリックや送信で別のページへ移ると、結果に `navigated: <URL>` が付きます。`page_id` はそのまま使えます。`url` で指定しているときは、続きに移動先の URL を渡します。POST は自動で再送しません。

#### ページの保持（`page_id`）

`browse` に `url` を渡すと、本文の前に `page_id: p_k3x9a2qf` のような 1 件が付きます。続きの操作に渡すと、入力途中の値を保ったまま操作でき、リンクやフォームで移動しても Cookie を引き継ぎます。

```text
browse    {"url": "https://example.com/login"}                                    → page_id: p_k3x9a2qf
interact  {"page_id": "p_k3x9a2qf", "selector": "#user", "action": "fill", "value": "taro"}
interact  {"page_id": "p_k3x9a2qf", "selector": "button", "action": "click"}      → navigated: https://example.com/home
browse    {"page_id": "p_k3x9a2qf", "url": "https://example.com/settings"}        → ログインしたまま開く
```

- Cookie はページごとに分かれています。`url` だけで新しく開いたページは、ログインしていない状態から始まります。ログインしたまま別の URL を開くには、`browse` に `page_id` と `url` の両方を渡します。両方を受け取るのは `browse` だけです。
- `js` は開いたときの指定が続くので、`page_id` と一緒に渡す必要はありません。`js` なしで開いたページを、あとから `js: true` に変えることはできません。
- 30 分使わないページと、50 件を超えた分の古いページは自動で閉じます。サーバーを再起動したときも消えます。閉じたページの `page_id` を渡すと、開き直すよう促すエラーを返します。
- `page_id` で開いたページも、`url` で指定できます。同じ URL のページが複数あるときは、最後に読み込んだものを使います。転送されたページは、転送先ではなく最初に渡した URL で指定します。

`fill` は文字の入力欄と選択欄に使います。チェックボックスとラジオボタンは `click` で切り替えます。

入力値がページの条件（`required`、`pattern`、`min` など）を満たさないときは、フォームを送信せず、項目ごとの理由をエラーで返します。`novalidate` と `formnovalidate` があれば検証しません。

ページ本文の上限は 20 MB です（展開後）。超えるページは途中で切らずにエラーにします。

#### 普段と違うページの知らせ

`browse`、`semantic_tree`、`query`、`evaluate` は、ページが期待と違うときだけ、本文の前の 1 件で知らせます（`browse` では `page_id` の次の行から）。本文はそのまま返し、`isError` は付けません。

```json
{"content":[{"type":"text","text":"page_id: p_k3x9a2qf\nstatus: 500"},{"type":"text","text":"不調です"}]}
```

| 行 | 意味 |
|----|------|
| `status: 500` | 状態番号が 200 以外 |
| `redirected: <URL>` | 転送されて別の URL に着いた。`url` で続けるときは、元の URL を渡します |
| `cached: loaded 3m5s ago` | 保持していた内容を返した（`browse` だけ） |
| `blocked: ...` | ボット対策（Cloudflare、AWS WAF、DataDome、HUMAN）のページが返ってきた |
| `not followed: ...` | ページの script が別のページへ移ろうとして失敗した。移る前のページを返します。失敗したのは移動だけなので、送信などの操作はやり直さないでください |
| `needs js: ...` | ページの script が動かないと内容がほとんどない。`js: true` で読める見込みがあるか、Uzura では動かせない可能性があるかも示します |

`interact` などでページを移動したときは、`navigated` の結果に `blocked`、`not followed`、`needs js` を足します。移動しなかったときも、`not followed` は付きます。

一度開いたページは、同じ URL なら取り直しません。最新の内容が必要なときは、`browse` に `reload: true` を渡します。渡した `url` を取り直し、`page_id` だけならいまの URL を取り直します。Cookie は残り、入力途中の値は消えます。フォームの送信結果のページでは、送信をやり直さず、その URL を GET で開きます。

#### ページの script

既定では、ページの script も、`onclick` や `onsubmit` などの属性も実行しません。リンク移動、入力、送信、チェックボックス、Cookie はそのまま使えます。`evaluate` に渡した script は、`js` の指定に関係なく動きます。

script が内容を作るページなど、既定で足りないときは `js: true` を渡します。

- `js: true` のページと既定のページは、同じ URL でも別に保持します。`url` で続けるときは同じ値を渡してください。移動したときは、結果に `js: true` が付きます。
- 実行時間の上限は 1 ページ 10 秒、`setTimeout` などを待つのは 1 秒までです。
- インターネット上のページは、LAN や `localhost` 宛ての通信ができません（外部 script の読み込み、script によるページ移動、favicon と CSS の先読み）。この機械のインターフェースに付いた公開アドレスにも届きません。ルーターやクラウドの NAT の外側にある公開アドレスと、近くの機器に付いた公開 IPv6 アドレスは対象外です。
- 次の移動は止めません。指定した URL を開くとき、`interact` でクリックや送信をしたとき、`evaluate` に渡した script が移動するとき（その script が動かしたページ側の関数や getter の移動も、区別できないので含みます）。開いたページ自体が LAN、`localhost`、この機械にある場合も、手元の開発サーバーを見られるように止めません。
- 未対応: ES modules、`fetch` / `XMLHttpRequest`、`localStorage`、`document.write`、後から追加した script の実行、CSP。

### Go のコードから使う

```bash
go get github.com/nyasuto/uzura
```

```go
b := uzura.New()
p, err := b.Open(ctx, "https://example.com/login")
if err != nil {
	return err
}
user, err := p.Find("#user")
if err != nil {
	return err
}
if _, err := user.Fill(ctx, "taro"); err != nil {
	return err
}
if _, err := user.Submit(ctx); err != nil { // リンクやボタンは Click
	return err
}
fmt.Println(p.URL(), p.Markdown())
```

| 型 | できること |
|----|------------|
| `Browser` | `Open` でページを開く。同じ `Browser` のページは Cookie を共有するので、別のログインが必要なら `New` でもう 1 つ作る |
| `Page` | `URL`、`StatusCode`、`ContentType`、`Title` で状態を見る。`Text`、`Markdown`、`HTML`、`SemanticTree` で読む。`Find` と `FindAll` で要素を探す。`Goto` で移動する |
| `Element` | `Text`、`Attr`、`HTML` で読む。`Click`、`Fill`、`Submit` で操作する。中の要素も `Find` と `FindAll` で探せる |

- ページの script は既定で動きません。動かすときは `b.Open(ctx, url, uzura.WithScripts())` と指定します。できることと制限は [MCP の `js`](#ページの-script) と同じです。
- 404 などの状態番号はエラーになりません。`StatusCode` で確かめてください。PDF や画像も HTML として読むので、種類は `ContentType` で見分けます。
- `SemanticTree` が `[link#12]` のように番号を付けた要素は、`p.Find("node:12")` で取れます。LLM に番号を選ばせるときに使います。リスト、見出し、表の中のリンクには番号が付かないので、`p.FindAll("li a")` のように探してください。
- エラーは `errors.Is(err, uzura.ErrNotFound)` のように見分けます。入力の条件を満たさないフォームは送信されず、項目ごとの理由が `*uzura.ValidationError` で返ります。
- 1 つの `Page` を複数の goroutine から同時に使うことはできません。`Browser` は同時に使えます。どちらも閉じる必要はありませんが、`Browser` は使い回してください。1 つごとに接続を持ち、最後に使ってから 90 秒残ります。
- 渡された URL は、LAN や `localhost` でもそのまま開きます。ほかの人が入力した URL を開くときは、`uzura.New(uzura.WithPublicOnly())` を使ってください。先に URL を調べるだけでは、転送や DNS の変化で LAN に届くのを防げません。

関数の説明は `go doc -all github.com/nyasuto/uzura` で読めます。

#### chromedp から移るとき

| chromedp | uzura |
|----------|-------|
| `NewContext` | `uzura.New()` |
| `Navigate` | `b.Open`、同じページで続けるなら `p.Goto` |
| `Click`、`SendKeys`、`Submit` | `p.Find` で取った要素の `Click`、`Fill`、`Submit` |
| `Text`、`OuterHTML`、`AttributeValue` | 要素の `Text`、`HTML`、`Attr` |
| `Nodes` | `p.FindAll` |
| `WaitVisible` など | 不要。`Open` と `Click` は、移動先を読み込み終えてから戻る |
| `Evaluate`、`Screenshot` | なし |

#### 互換性

v1 までは、使い方が変わる更新もあります。そのときは PR のタイトルに `!` を付け、直し方をここに書きます。

### CLI

```bash
# HTML パース（stdin / ファイル）
echo '<div><p>Hello</p></div>' | uzura parse
uzura parse --format markdown index.html

# URL フェッチ
uzura fetch https://example.com
# --js で script による移動に失敗したときは、移る前のページを出力し、stderr に警告を出す（終了コードは 0）
uzura fetch --format markdown https://example.com
uzura fetch --format semantic --semantic-depth 5 https://example.com
uzura fetch --js https://example.com   # ページの script を実行してから出力
uzura fetch --obey-robots https://example.com   # robots.txt が禁じるページ、転送先、script は取りにいかない
# 既定では robots.txt を確認しない。規則は --user-agent の先頭の名前で選び、既定では「Mozilla」になる
# robots.txt の取得が 5xx や通信エラーで失敗したホストには接続しない（404 などの 4xx なら制限なしとみなす）

# CDP サーバー起動
uzura serve --port 9222
uzura serve --js                       # ページの script を実行する

# WPT テスト
uzura wpt path/to/test.html
```

出力フォーマット: `text`（デフォルト）, `json`, `html`, `markdown`, `semantic`

### CDP サーバー（Puppeteer / chromedp）

```javascript
const puppeteer = require('puppeteer-core');
const browser = await puppeteer.connect({
  browserWSEndpoint: 'ws://localhost:9222/devtools/page/default'
});
const page = await browser.newPage();
await page.goto('https://example.com');
const title = await page.title();
console.log(title);
```

ページの script を動かすには `uzura serve --js` で起動します。`page.evaluate()` は `--js` がなくても使えます。

Puppeteer の `page.click()` でリンクやボタンを押すと、`page.waitForNavigation()` で移動を待てます。レイアウトは計算しないので、`getBoundingClientRect()` などが返す位置は、要素を特定するための仮の値です。画面上の見た目の座標を指定したクリック、キーボード入力（`page.type()`）、Playwright の `page.click()` には未対応です。

CDP サーバーには認証がないため、既定では自分のマシン（`127.0.0.1`）からの接続だけを受け付けます。コンテナの外など、別のマシンから使うときは `uzura serve --host 0.0.0.0` で待ち受けを広げ、接続元はファイアウォールなどで制限してください。

- Web ページからの接続（`Origin` が別サイトのもの）は拒否します。
- ホスト名で接続できるのは `localhost` と `--host` に指定した名前だけです。それ以外は IP アドレスで接続してください。

## 開発

```bash
# 全品質チェック + ビルド
make all

# テスト
make test

# ベンチマーク
make bench
make bench-report

# カバレッジ
make cover

# WPT テスト
make wpt-fetch   # 初回のみ: WPT スイートをダウンロード
make wpt

# E2E テスト（Node.js 必要）
make e2e
```

## アーキテクチャ

```
*.go            公開する Go API（Browser / Page / Element）
cmd/uzura/      CLI
internal/
├── dom/        DOM ツリーとノード型（WHATWG 準拠）
├── html/       HTML パーサー（golang.org/x/net/html アダプター）
├── css/        CSS セレクターエンジン（cascadia アダプター）
├── js/         JavaScript エンジン（goja 統合、ES6 対応）
├── cdp/        CDP WebSocket サーバー
├── network/    HTTP フェッチャー（Cookie, リダイレクト, robots.txt）
├── page/       ページライフサイクル管理
├── mcp/        MCP サーバー（6 ツール）
├── markdown/   DOM → Markdown 変換（readability 統合）
├── semantic/   セマンティックツリー構築（AI 向け構造化表現）
├── wpt/        WPT テストランナー
├── bench/      ベンチマークスイート
└── errors/     Sentinel エラー型
```

## 依存ライブラリ

| ライブラリ | 用途 |
|-----------|------|
| `golang.org/x/net/html` | HTML5 パーサー（WHATWG 準拠） |
| `github.com/andybalholm/cascadia` | CSS セレクターエンジン |
| `github.com/dop251/goja` | JavaScript エンジン（pure Go） |
| `github.com/coder/websocket` | CDP サーバー用 WebSocket |
| `github.com/andybalholm/brotli` | Brotli 圧縮の展開 |
| `golang.org/x/text` | 文字エンコーディング変換 |
| `codeberg.org/readeck/go-readability/v2` | Markdown 本文抽出 |

## 着想

[Lightpanda](https://github.com/lightpanda-io/browser)（Zig 製 AI 特化ヘッドレスブラウザ）の思想を Go で再解釈したプロジェクトです。

## ライセンス

MIT
