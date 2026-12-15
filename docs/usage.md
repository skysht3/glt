# GLTの使い方

[導入手順](../README.md)で作成した実行ファイルを使う。
以下ではPATHが通っている場合の名前を `glt` と表記する。
全コマンドの概要とMCPの対応は[コマンドリファレンス](commands.md)を参照。

## CLI

```sh
glt --help
glt --root ./internal files --glob '*.go'
glt --json search -i --limit 5 'engine' internal
glt search --regex --count '^func ' internal
glt read --from 1 --to 20 cmd/glt/main.go
glt wc cmd/glt/main.go
glt stat internal
glt sha256sum go.mod
```

オプションは位置引数の前に置く。
ハイフンで始まるファイル名や検索語は `--` の後に渡す。
パスはルート相対とし、JSONでは区切りに `/` を推奨する。
`..`、絶対パス、ドライブ指定は使えない。
内蔵のファイル操作では先頭の `./`、WindowsではOS標準の区切りも使える。
末尾の区切りはディレクトリ指定として扱う。
例えば `stat ./sub/` はディレクトリなら成功し、`rm file/` で通常ファイルを削除することはできない。
外部プログラムへの引数や文字列処理にはこの変換を適用しない。
共通オプションはコマンド名の前に置く。
読み取り系の基本操作ではコマンド名の直後にも指定できる。
書き込み、許可する外部プログラム、セッションなどは[追加操作と権限設定](operations.md)を参照。

| 共通オプション | 既定 | 意味 |
|---|---|---|
| `--root DIR` | 現在のディレクトリ | 起動時に開く読み取りの起点 |
| `--jobs N` | GOMAXPROCSと4の小さい方 | 同時に実行するグループ数。1～32。MCPでは接続中の要求で枠を共有 |
| `--timeout 5s` | 0（無期限） | 単発要求またはバッチ全体の期限。MCPではツール呼び出しごとに適用 |
| `--max-bytes N` | 65,536 | 整形した結果JSONのバイト予算。512～4,194,304。CLIの通常表示にも同じページ分割を適用 |
| `--code-cache` | 無効 | MCP接続内のコード解析で、内容を再確認したグラフを最大1件再利用 |
| `--json` | 無効 | 単発CLIをJSONで返す。バッチは常にJSON配列 |

### 操作と入力

| CLI / MCP | JSON引数 | 処理 |
|---|---|---|
| `read` / `glt_read` | `path`、任意で `from` `to` `offset` | UTF-8テキストを取得。行は1始まり、終端を含む。省略または0なら先頭か末尾まで。LFとCRLFを保持 |
| `files` / `glt_files` | 任意で `path` `glob` `hidden` `offset` `limit` | 通常ファイルを再帰列挙。ディレクトリごとに名前順で探索 |
| `search` / `glt_search` | filesと同じ引数に加え、必須の `patterns`、任意で `regex` `ignore_case` `count` `before` `after_lines` | いずれかの条件に一致した行を1行1件として返す。通常表示はパス、行番号、本文 |
| `wc` / `glt_wc` | `path` | LF数、ASCII空白で分けた語数、バイト数。末尾に改行のない最終行はLF数に入らない |
| `stat` / `glt_stat` | `path` | ファイルまたはディレクトリの種別、OSが返すサイズ、更新時刻（UTC） |
| `sha256sum` / `glt_sha256sum` | `path` | ファイル内容のSHA-256。バイナリも対象 |
| `data` / `glt_data`、`md` / `glt_md` | `args`、任意で `input` `offset` | [設定と文書](analysis.md)を解析。引数配列の末尾にファイルを置くか本文を渡す |
| `code` / `glt_code`、`impact` / `glt_impact` | `args`、任意で `offset`、差分は `input` も可 | [コードと変更影響](analysis.md)を解析。対象パスは配列の末尾、既定は `.` |
| `batch` / `glt_batch` | `jobs` | 操作ごとにCLIの操作名を `op` に指定。1～32件の順序付き配列。依存関係を指定可能。ネストは不可 |

`files` と `search` の探索起点は既定で `.` になる。
`--glob` は [path.Match](https://pkg.go.dev/path#Match) の規則でファイル名だけに適用する。
既定では走査中にドットで始まる名前を飛ばす。
`--hidden` はそれらも含める。
明示指定した起点は隠し項目でも対象にする。
Gitの無視規則やWindowsの隠し属性は適用しない。

検索語は固定文字列が既定で、CLIでは位置引数1個または `-e` の繰り返し、MCPとバッチでは `patterns` の配列で渡す。
1～32個、各1～4,096 Bを受け付ける。
`--regex` はGoの正規表現、`-i` は大文字と小文字を区別しない照合、`--count` は一致行の合計だけを返す。
`--count` と結果のページ指定は併用できない。
検索の各行は改行を除いた状態で照合する。
ディレクトリ検索では、一部のファイルを読めなくても他のファイルの検索を続ける。
異常が判明したファイルの一致は先頭からすべて除外し、集計や続きの位置にも含めない。
表示件数が上限に達した場合も、そのファイルの検査は最後まで続ける。
探索起点自体のエラーやキャンセルは要求の失敗となる。

### 一致箇所と前後行をまとめる

```sh
glt --json search --before 2 --after 3 --limit 5 'func ' internal/core
```

`glt_search` では `{"patterns":["func "],"path":"internal/core","before":2,"after_lines":3,"limit":5}` と指定する。
`after` はバッチの依存指定に使う。
前後は各0〜256行で、文脈取得と `count` の併用はできない。
通常表示では一致行を `:`、文脈行を `-` で区別する。
JSONでは同一ページ・同一ファイルの重なる区間と隣接区間をまとめる。
`line` が先頭行番号、`lines` が改行を除いた本文の配列、`hits` が一致行番号の配列で、いずれの行番号もファイル先頭を1とする。
`limit` と `next_offset` は一致行数で数える。
別ページでは同じ文脈が再び現れることがある。

前方の履歴は同時検索で共有する。
1行あたりの保持上限は1 MiBを最大要求行数で割った値になる。
同一バッチに前方1行と256行の要求があると、どちらも1行の上限が4,096 Bになる。
長い行を含む場合、前方1行だけを単独で検索すると取得できる場合がある。
`truncated` と `next_offset` は次の一致があることを示す。
`context_omitted` は今回返した一致の前後行が履歴・返信予算のために省略された場合や、後続行の範囲内で次の一致が別ページに送られた場合に付く。
ファイル先頭・末尾を越える行は対象外であり、文脈を取り終えた後に次のページが生じても省略扱いにはしない。
先頭の一致に文脈を付けられない場合は従来の `line` と `text` に戻り、必要に応じて `clipped` が付く。
足りない範囲は `read` で取得する。

### 不完全な検索結果の読み方

```json
{"op":"search","status":"incomplete","incomplete":true,"count":2,"skipped":1,"issues":[{"path":"sub/b","reason":"invalid_utf8"}],"error":"some paths could not be processed"}
```

- `incomplete: true` は対象から除外したファイルやディレクトリがあることを示す。上の2件は検査を完了したファイルだけの一致行数である。
- `skipped` は今回の走査で除外したパス数。読めなかったディレクトリは1件で、配下の件数は推測しない。`skipped_binary` はこのうちNULを検出した数。
- `issues` はルート相対パスと理由の例を最大8件返す。返信予算では一致結果を優先するため、例や長いパスを省くことがある。各ページで最初から探索するので、ページ間で除外数を合算しない。
- 理由は `binary`（NUL）、`invalid_utf8`（UTF-8として不正）、`line_too_long`（改行を含め1行が1 MiB超）、`denied`、`not_found`、`not_regular`、`invalid_path`、`io_error`。文字コードの推定や変換は行わない。
- NULによる除外だけの場合は従来の `ok` または `no_match` と終了コードを保つ。それ以外の除外があれば `status` は `incomplete` となり、CLIは結果を出して2で終了する。通常表示の除外情報は標準エラーに出る。MCPは単発なら `isError` が立つが、結果の本文は取得できる。バッチの `after` は `incomplete` を成功に含めない。
- 単一ファイルの明示指定で内容を処理できないときは `unsupported` などの失敗を返す。読み込みに失敗しても、同じ走査で得た `files` の一覧には影響しない。サブディレクトリの列挙自体が失敗した場合は一覧にも除外を示す。

### 省略された結果を続きから取得する

```sh
glt --json files --limit 2 internal/core
glt --json files --limit 2 --offset 2 internal/core
```

`limit` の既定値0は件数指定なしを表す。
次の位置を示す `next_offset` があれば、同じ条件のまま `next_offset` を次の `offset` に渡す。
`files` と `search` では先頭からの件数、`read` では指定した行範囲の先頭からのバイト数である。
通常表示では続きの位置を標準エラーに出す。
1件の検索本文がページに収まらない場合は `clipped` を付ける。
必要に応じて該当する `path` と `line` を使い、`read` の `from` と `to` に同じ行番号を入れて読み直せる。
各回でファイルシステムを読み直すため、途中で内容が変わると結果がずれることがある。

バッチはJSON配列の予算を各ジョブに均等配分し、終了状態や再取得位置のための領域を確保する。
1件の予算が384 B未満になる要求は受け付けない。
パス自体が収まらない場合は `limit` エラーを返す。
予算にはMCPのJSON-RPC外枠、テキストの再エスケープ、入力検証エラー、標準エラーを含めない。
バッチの標準入力とMCPの1メッセージの入力上限は1 MiBである。

## MCPの接続例

ホストが `mcpServers` を使う場合の例を示す。
実行ファイルと作業ディレクトリは実際の絶対パスに置き換える。
Windowsでは例えば `C:/Tools/glt.exe` と `C:/Work/project` を指定する。

```json
{
  "mcpServers": {
    "glt": {
      "command": "/opt/tools/glt",
      "args": ["mcp", "--root", "/work/project", "--timeout", "30s", "--max-bytes", "16384"]
    }
  }
}
```

CodexのTOML形式では次のように指定する。

```toml
[mcp_servers.glt]
command = "/opt/tools/glt"
args = ["mcp", "--root", "/work/project", "--timeout", "30s", "--max-bytes", "16384"]
```

次は `glt_batch` の引数であり、同じJSONをCLIの `glt batch` に標準入力で渡せる。

```json
{
  "jobs": [
    {"op":"search","path":"internal","patterns":["func ","type "],"glob":"*.go","limit":5},
    {"op":"read","path":"go.mod","to":3},
    {"op":"wc","path":"go.mod"},
    {"op":"sha256sum","path":"go.mod"}
  ]
}
```

JSON-RPCは標準入出力で送受信する。
ホストが通常のテキストだけを扱う場合にも結果を取得できるよう、JSONを1個のテキストブロックで返す。
同じデータを `structuredContent` に重複して含めない。
単発はオブジェクト、バッチは入力と同じ順序の配列になる。
上の例では `wc` と `sha256sum` が同じ読み込みを共有する。
`read` は必要な行までを独立して読む。

## 終了状態と権限

- `ok` は正常終了、`no_match` は該当なし。単発CLIの検索で該当なしは終了コード1、空の一覧は0。
- `invalid`、`not_found`、`denied`、`io_error`、`unsupported`、`limit` は失敗。単発CLIは終了コード2。
- `timeout` は124、`canceled` は130。処理は待機中、行やチャンクの境界などで中止を確認する。ブロック中のOS呼び出しが期限どおりに戻る保証はない。
- バッチで一部が失敗しても他の結果を返す。CLIは失敗時に非ゼロで終了する。MCPは全件失敗時に `isError` が立つため、部分失敗は各 `status` を確認する。スキーマ違反など要求自体の失敗は全体エラーになる。

ルートは信頼するホストが指定する。
`os.Root` 内で通常ファイルを開き、探索中はシンボリックリンクをたどらない。
明示指定したパスの途中にあるリンクは、ルート内でOSとGoが許す場合に解決され得る。
ファイル名の除外やルート指定は、機密ファイルを自動で識別する機能ではない。
マウント、特殊なファイルシステム、共有フォルダーへの到達性はOS側の制御も必要になる。
外部コマンド実行と書き込みは既定で無効。
GLT自身にはネットワーク待受、テレメトリ、永続ログ、自動設定、更新確認を設けていない。
明示して起動した外部プログラムの挙動や接続先は別途管理する。
