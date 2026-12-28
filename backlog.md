# バックログ

作業の正本は [GitHub Issues](https://github.com/nyasuto/uzura/issues) です。
この文書には、Issue の本文だけでは分からないことを書きます。Issue を閉じたら、対応する行も消してください。

最終確認: 2026-12-28（`main` の `b69b774` で動作とコードを確認）

## 決まっていること

- **軸**: pure Go で組み込める、トークン効率の良い抽出エンジン。リンクとフォームで行動できる。
- **ページの script は既定で実行しない。** 必要なときだけ、MCP の `js` や CLI の `--js` で指定する（2026-12-28 に決定。2026-07-15 の [#32](https://github.com/nyasuto/uzura/issues/32) の判断と同じ）。互換性テストの 30 サイトで、JavaScript の実行によって本文が変わったのは 1 サイトの 1 行だけだった。追加の時間は中央値 0.17 秒で、8 サイトでは 1 秒を超えた。

進める順:

1. `page_id`（[#33](https://github.com/nyasuto/uzura/issues/33)）
2. 出力の削減（[#34](https://github.com/nyasuto/uzura/issues/34)、[#35](https://github.com/nyasuto/uzura/issues/35)、[#41](https://github.com/nyasuto/uzura/issues/41)）
3. 公開 Go API（[#38](https://github.com/nyasuto/uzura/issues/38)）

#32 の Web API の追加は、これらより後にする。

## Issue の現状

優先度は Issue のラベルのまま。

| Issue | 優先度 | `main` での状況 |
|---|---|---|
| [#33](https://github.com/nyasuto/uzura/issues/33) `page_id` によるセッション | high | 一部済み。クリックや送信による移動の追従と、ページ単位の Cookie は #91 で対応。`page_id`、寿命の管理、上限数は未着手で、ページは URL と `js` の有無をキーに保持し続ける |
| [#34](https://github.com/nyasuto/uzura/issues/34) text 出力の空白と option | medium | 未着手。連続した空行と、全 option の文字列がそのまま出る |
| [#35](https://github.com/nyasuto/uzura/issues/35) query 0 件時のヒント | medium | 未着手。`total: 0` だけを返す |
| [#36](https://github.com/nyasuto/uzura/issues/36) `search` ツール | medium | 未着手 |
| [#37](https://github.com/nyasuto/uzura/issues/37) interact のアクション | medium | 一部済み。`submit` と、クリックによる checkbox / radio の切り替えは #91 で対応。`select`、`check` / `uncheck`、`press`、`hover` は未着手 |
| [#38](https://github.com/nyasuto/uzura/issues/38) 公開 Go API | medium | 未着手。すべて `internal/` にある |
| [#32](https://github.com/nyasuto/uzura/issues/32) fetch / XHR / storage / history | low | `main` にはない。以前の実装が `experiment/js-web-apis` ブランチにある。`location` は #91 で別に実装したため、そのままは取り込めない。使えるのは `js` を指定したときだけになる |
| [#39](https://github.com/nyasuto/uzura/issues/39) 操作レシピ | low | 未着手。#33 が先 |
| [#40](https://github.com/nyasuto/uzura/issues/40) トークン効率の計測 | low | 未着手 |
| [#41](https://github.com/nyasuto/uzura/issues/41) NodeID で query | low | 未着手。NodeID は `interact` の `node:N` でだけ使える |
| [#66](https://github.com/nyasuto/uzura/issues/66) UA の上書き | low | 未着手。CDP で受け取るが適用しない |
| [#67](https://github.com/nyasuto/uzura/issues/67) リダイレクト回数 | low | #91 で修正済み。`TestRedirectLimitIsPerRequest` で確認しているので閉じてよい |

## Issue にしていない候補

- **MCP の新しい仕様への対応。** サーバーは `2024-11-05` 固定。[2026-07-28 版](https://modelcontextprotocol.io/specification/2026-07-28/changelog)は `initialize` と `ping` を廃止し、`server/discover` を必須にした。いまは `server/discover` に method not found を返す。新版はツールをまたぐ状態を、サーバーが発行した ID を引数で渡す形で扱うので、#33 の `page_id` と一緒に設計するとよい。
- **実サイトテストが失敗を見逃す。** `internal/mcp/compat_test.go` は、ツールがエラーを返しても警告をログに出すだけで成功になる。全サイトの名前解決に失敗する環境でも `TestCompat_BrowseText` は成功した。
- **goja の panic 後に残りの script が動かない。** panic した script があると、同じページの後続の script も実行されない。例にしていた `"\u{10ffff}"` は goja の更新で解消した。
- **`browse` の未知の `format`。** `semantic` などを渡すと、エラーにならず text を返す。
- **CDP のキーボード入力と Playwright のクリック。** Puppeteer の `page.click()` は動くが、`page.type()` に必要な `Input.dispatchKeyEvent` と、Playwright の `page.click()` は未対応。Playwright は 32 KB を超える script を送るため、WebSocket の読み取り上限で切断される。非同期ジェネレーターは goja が解釈できないので、CDP から来た script では同期の形に置き換えている（`internal/cdp/syntax.go`）。
- **`interact` の `node:N` の説明。** ツール定義に書かれておらず、AI からは使えることが分からない。
- **既定の User-Agent。** Chrome 130 のまま固定されている。
- **PDF や画像を開いたとき。** HTML として読むので、意味のない文字列が本文になる。読めない理由として `Content-Type` を返すとよい。
- **ボット対策の検知。** Cloudflare と AWS WAF は、公式文書にある応答ヘッダーで見分ける。DataDome と HUMAN は、拒否された応答の本文に含まれる文字列で見分けており、実サイトでは確認していない。
- **互換性の再測定。** 30 サイトの結果は 2026-04-05 のもので、Phase 13 以降の改善も #91 も反映していない。手順は [`docs/site-compat/prompt.md`](docs/site-compat/prompt.md)。
- **300 行を超えるファイル。** `cdp/domain_dom.go`、`markdown/converter.go`、`js/binding_element.go`、`dom/node.go`、`wpt/harness.go`。

## 参考値

| 指標 | 値 | 出どころ |
|---|---|---|
| WPT パス率 | 13.7%（205 / 1,493） | [週次実行 2026-12-28](https://github.com/nyasuto/uzura/actions/runs/52205859567) |
| 実サイト（5 サイト） | 接続エラーなし。ただし Stack Overflow は h1 が取れず、ボット検知に止められている可能性がある | [週次実行 2026-12-28](https://github.com/nyasuto/uzura/actions/runs/52208268366) |
