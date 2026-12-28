# Uzura

AI エージェント向けのミニマルなヘッドレスブラウザ。pure Go で、描画はしない。
使い方と対応範囲は `README.md`、未着手の作業は `backlog.md` と GitHub Issues にある。
`docs/archive/` は過去の記録なので、現状の根拠や作業の指示として使わない。

## コマンド

```bash
make build                 # ./uzura をビルド
go test ./... -race        # 単体テストと MCP のサブプロセステスト
golangci-lint run          # lint（go vet を含む）。CI が見るのは新しい指摘だけ
make e2e                   # Puppeteer / Playwright から CDP 接続（要 Node.js）
make wpt                   # Web Platform Tests（初回は自動でダウンロード）
go test ./internal/bench/ -bench=. -benchmem                      # ベンチマーク
go test ./internal/mcp -run TestOutputSize -update-output-sizes   # MCP の出力サイズの記録を更新
go test -tags compat -run TestCompat ./internal/mcp/ -v -count=1  # 実サイト接続
```

変更したパッケージのテストを先に回し、PR の前に全体を通す。CDP を触ったら `make e2e` も実行する。
MCP の出力が変わると `TestOutputSize` が落ちる。意図した変更なら記録を更新し、増減が PR の差分に出るようにする。
実サイトのテストは PR の CI に入れず、週次で動かしている。接続エラーでも成功扱いになるので、ログの `WARNING` を必ず見る。

## 構成

```
uzura（公開 API）───┐
cmd/uzura ─┬─ mcp ──┤
           ├─ cdp ──┼─ page ─┬─ js ─────── dom
           └─ fetch ┘        ├─ css ────── dom
                             ├─ html ───── dom
                             └─ network
```

- `internal/page` が読み込み、script 実行、クリック、フォーム送信をまとめる。MCP と CDP で共通の動作はここに置く。
- ルートの `*.go` が公開 API。`internal/page` を包むだけにし、動作は `internal` に置く。MCP の `PageSession` は `page_id` と自動で閉じる処理のためのもので、公開 API とは別に持つ。
- `internal/dom` はほかの internal パッケージに依存させない。
- `cmd/uzura` は引数の解釈と出力だけにする。
- `internal/markdown` と `internal/semantic` が AI 向けの出力、`internal/wpt` が WPT ランナー。

## 守ること

- 公開 API の引数、戻り値、公開フィールドに `internal` の型を出さない。使い方が変わる変更は、PR のタイトルに `!` を付け、README の「互換性」に直し方を書く。
- 公開 API のページは `Close` されない。裏で動く処理を足すときは、`Close` されなくても終わるようにする（`TestPagesAreFreed`）。
- cgo を使わない。単一バイナリと `go install` を保つため、C に依存するライブラリは入れない。
- CSS の描画、画像のデコード、レイアウト、GPU 処理は実装しない。
- ページの script と `onclick` などの属性は、呼び出し側が指定したときだけ実行する（`page.Options.EnableScripts`、MCP の `js`、CLI の `--js`）。リンク、フォーム、Cookie は指定なしで動かす。
- ページが起こす通信（script、favicon や CSS の先読み）は `page.pageFetcher` を通し、公開ページから LAN や localhost へ届かないようにする。通信手段を足すときは、ヘッダーを `network.SiteHeaders` で付け、結果を使うものは `requestInterceptor` にも見せる。script によるページ移動は `js.VM` の `setPendingNavigation` を通す。
- エラーは戻り値で返し、panic しない。goja は入力によって panic するので、ページの script は `js.VM` の `guard` を通して実行する。
- `uzura mcp` の stdout は JSON-RPC 専用。ログやページの `console.log` は stderr に出す。
- POST を自動で再送しない。
- MCP ツールを変えたら、ツール定義（`description` と `inputSchema`）と README の表も合わせて直す。
- MCP の動作は、`uzura mcp` を子プロセスで起動するテストで確認する（`internal/mcp/testutil_test.go`）。手動でのサーバー再起動を前提にしない。

## 書き方

- 公開する名前には英語の godoc コメントを付ける。
- テストはテーブル駆動を基本にし、外部サイトの代わりに `httptest.Server` を使う。
- 1 ファイル 1 関心事、300 行を目安に分ける。
- コミットと PR のタイトルは Conventional Commits（`feat(page): ...`、`fix(cdp): ...`）。

## 仕様の確認

MCP、CDP、Go、依存ライブラリは更新が速い。記憶だけで実装せず、公式の仕様とリポジトリの実際のバージョンを確認する。
Go と依存のバージョンは `go.mod`、CI の内容は `.github/workflows/` を正とし、この文書には書き写さない。
