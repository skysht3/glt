# GLT コマンドリファレンス

GLTのCLIで利用できるコマンドと、MCPからの呼び出し先を一覧にする。詳しい引数や制約は各ガイドを参照。
コマンドの前に共通オプションを置き、操作のフラグは位置引数の前に置く。パスは原則として `--root` からの相対パス。
以下の例は `glt` がPATHにあり、対象ファイルが存在する場合の例である。

- [基本操作と出力制御](usage.md)
- [内蔵ツール・権限・外部実行・セッション・バッチ](operations.md)
- [構造化データ・文書・コード・差分・ログ](analysis.md)

## 操作の探し方

`glt help`（T1）から、`glt help search`・`analyze`・`batch`（T2）、`glt help limits`・`safety`（T3）へ進める。`glt --json help` とMCPの `glt://help/start` は同じ目次を返す。[説明の選び方](usage.md)も参照。

## ファイル探索・読み取り

| コマンド | 処理 | CLI例 | MCP |
|---|---|---|---|
| `files` | 通常ファイルを再帰的に列挙 | `glt files --glob '*.go' internal` | `glt_files` |
| `search` | 固定文字列・正規表現・複数語OR・AND検索、件数、前後文脈、文字抜粋、フィールド・Markdown節指定、分割抜粋、配列内AND、JSONLの部分検索 | `glt search --before 2 --after 3 'func ' internal` | `glt_search` |
| `read` | UTF-8本文または指定行範囲を取得 | `glt read --from 10 --to 20 README.md` | `glt_read` |
| `stat` | 種別、サイズ、更新時刻 | `glt stat README.md` | `glt_stat` |
| `wc` | LF数、ASCII空白で区切る語数、バイト数 | `glt wc README.md` | `glt_wc` |
| `du` | 通常ファイルの論理バイト数を合計 | `glt du internal` | `glt_tool` |

検索の既定は固定文字列。一致行の集計は `--count`、正規表現は `--regex`、大小文字の区別なしは `-i`、複数語は `-e` を繰り返す。Gitの無視規則は解釈しない。

## テキスト加工

次の全操作は MCP の `glt_tool` に操作名を `op` として指定する。ファイルの代わりにCLIの `--stdin`、MCPの `input`、バッチの `input_from` も利用できる。

| コマンド | 処理 | CLI例 |
|---|---|---|
| `head` | 先頭N行（既定10） | `glt head -n 5 README.md` |
| `tail` | 末尾N行（既定10） | `glt tail -n 5 README.md` |
| `nl` | 行番号付き本文 | `glt nl README.md` |
| `sort` | 行をUTF-8バイト順に並べ替え（`-r` で逆順） | `glt sort -r list.txt` |
| `uniq` | 隣接する同一行をまとめる（`-c` で件数） | `glt uniq -c list.txt` |
| `cut` | 1文字の区切りで指定フィールドを取得（1始まり） | `glt cut : 2 list.txt` |
| `tr` | 指定した1文字を別の1文字に置換 | `glt tr a b list.txt` |
| `fold` | Unicodeコードポイント数で行を折り返す | `glt fold -w 80 README.md` |
| `compact` | 同一の連続行を集約 | `glt compact test.log` |
| `outline` | 宣言らしい行とMarkdown見出しを正規表現で抽出 | `glt outline README.md` |

## 構造化データ・文書・コード解析

| コマンド | 処理 | CLI例 | MCP |
|---|---|---|---|
| `csv` | 2ファイルのキー照合。片側のみ・重複・空キーの件数と任意で開始行番号 | `glt csv compare --key ID --lines left.csv right.csv` | `glt_csv` |
| `data` | JSON、JSONL、YAML、TOMLの抽出、件数、変換、構造比較、内容ハッシュ | `glt data --get /server/port --size /routes config.yaml` | `glt_data` |
| `md` | Markdown見出し、節、コードブロック、リンク、アンカー検査 | `glt md --section build-and-try README.md` | `glt_md` |
| `code` | 宣言、本文、参照、呼び出し、経路、import、Mermaid | `glt code --refs graph.resolve internal/core` | `glt_code` |
| `impact` | 指定されたunified diffと宣言、参照元、関連テスト候補を照合 | `glt impact --diff changes.patch internal` | `glt_impact` |

`data` は `--get`、`--size`、`--pick`、`--to`、`--compare`、`--hash` に対応する。コード解析の対象はGo、TypeScript、JavaScript、Rust、Python。Go以外は字句解析による候補探索であり、Goでも完全な型解決を保証しない。
`impact` は差分を適用せず、変更前のツリーも自動取得しない。解析が部分的な場合は `incomplete` や根拠の分類を確認する。

## ファイルハッシュ

| コマンド | 処理 | CLI例 | MCP |
|---|---|---|---|
| `md5sum` | MD5（互換用途） | `glt md5sum file.bin` | `glt_tool` |
| `sha1sum` | SHA-1（互換用途） | `glt sha1sum file.bin` | `glt_tool` |
| `sha256sum` | SHA-256 | `glt sha256sum file.bin` | `glt_sha256sum` |
| `sha384sum` | SHA-384 | `glt sha384sum file.bin` | `glt_tool` |
| `sha512sum` | SHA-512 | `glt sha512sum file.bin` | `glt_tool` |

`glt_tool` のハッシュは `args` にパス1個を指定する。バッチはどのハッシュも `path` で指定する。MD5とSHA-1は安全性が必要な用途には適さない。

## パス・実行環境

MCPはすべて `glt_tool`。

| コマンド | 処理 | CLI例 |
|---|---|---|
| `basename` | パスの末尾名 | `glt basename a/b.txt` |
| `dirname` | 親ディレクトリ部分 | `glt dirname a/b.txt` |
| `realpath` | リンクを通らないルート内の実在パスの絶対名（`--allow-host` 必須） | `glt --allow-host realpath README.md` |
| `pwd` | ルート名（既定は `.`、`--allow-host` で絶対名） | `glt pwd` |
| `which` | 明示許可されたプログラムの解決済みパス | `glt --allow-exec git which git` |
| `env` | 子に渡す環境変数の一覧または指定した値 | `glt env` |
| `printenv` | 子に渡す環境変数の一覧または指定した値 | `glt --pass-env LANG printenv LANG` |
| `hostname` | ホスト名（`--allow-host` 必須） | `glt --allow-host hostname` |
| `whoami` | 渡すUSERまたはUSERNAMEの値（認証済みユーザーの確認には使えない） | `glt --pass-env USER whoami` |

環境変数は明示指定されたものだけが原則対象で、WindowsではSystemRootも含む。機密値を渡さない。

## 基本ユーティリティ

MCPはすべて `glt_tool`。

| コマンド | 処理 | CLI例 |
|---|---|---|
| `echo` | 引数を空白区切りで出力 | `glt echo hello` |
| `printf` | 限定書式（`%s` と `%%`）による文字列出力 | `glt printf '%s%%' 50` |
| `true` | 成功を返す | `glt true` |
| `false` | 偽を返す（単発CLIの終了コード1） | `glt false` |
| `:` | 何もせず成功を返す | `glt :` |
| `test` | ファイル・ディレクトリの存在や文字列の比較 | `glt test -f README.md` |
| `[` | `test` の角括弧形式（末尾に `]` が必要） | `glt '[' a = a ']'` |
| `sleep` | Go形式の時間指定で待つ（最大24時間） | `glt sleep 100ms` |
| `date` | 現在のUTC時刻（RFC3339） | `glt date` |

## ファイル変更

CLIとMCP起動時の `--write` が必要。MCPでは `glt_change` の `op` を指定する。

| コマンド | 処理 | 引数例 |
|---|---|---|
| `mkdir` | ディレクトリ1階層の新規作成 | `mkdir DIR` |
| `touch` | 新規ファイル作成または通常ファイルの時刻更新 | `touch FILE` |
| `cp` | 通常ファイルの本文をコピー | `cp SRC DST` |
| `mv` | 通常ファイルの移動（ハードリンク作成、元名削除） | `mv SRC DST` |
| `rm` | 指定した名前を削除（再帰削除なし） | `rm PATH` |
| `tee` | UTF-8入力を新規ファイルへ書き込み、同内容を返す | `tee --stdin FILE` |

`cp`、`mv`、`tee` は宛先を上書きしない。`mkdir` は親を再帰作成しない。変更操作の詳細と部分失敗時の注意は[権限設定ガイド](operations.md)を参照。

## 外部プログラム・統合実行

| コマンド | 処理 | MCP |
|---|---|---|
| `exec` | 許可済み外部プログラムを一度実行。標準入出力、終了コード、ログ集約（`--compact`、`--events go-test`） | `glt_exec` |
| `session` | 許可済み外部プログラムのセッションをJSON Linesで制御（start、read、write、list、kill） | `glt_session` |
| `batch` | JSONで1～32操作をまとめ、依存関係・中間結果を扱い、検索結果からの再読をまとめる | `glt_batch` |
| `mcp` | stdio MCPサーバーを起動 | CLIのみ |
| `version` | バージョン表示 | CLIのみ（MCPは初期化応答で通知） |
| `help` | CLIヘルプ表示（`--help`、`-h` も利用可能） | CLIのみ |

`exec`、`session` は起動時の `--allow-exec` が必要であり、別途インストールしたプログラムを使用する。外部プログラムはOS上の実行ユーザーの権限で動作するため、**GLTのルート制限は外部プログラムに適用されない**。必要な場合だけ信頼できるプログラムと呼び出し元に許可する。

## CLIの別名

| 別名 | 正式なGLTコマンド |
|---|---|
| `cat`、`slice` | `read` |
| `rg`、`grep` | `search` |
| `fd`、`find`、`ls` | `files` |

別名は既存のGNUコマンドやripgrep等との完全互換ではなく、GLTのオプションと動作を使用する。MCPとバッチでは正式な操作名を使う。

## MCP公開ツール一覧

| 既定で公開（13ツール） | 起動時の権限 |
|---|---|
| `glt_read`、`glt_files`、`glt_search`、`glt_wc`、`glt_stat`、`glt_sha256sum` | 読み取り |
| `glt_data`、`glt_csv`、`glt_md`、`glt_code`、`glt_impact` | 読み取り・解析 |
| `glt_tool` | 内蔵ユーティリティ。個別の操作が追加権限を必要とする場合がある |
| `glt_batch` | 起動時に許可された操作のみ |
| **追加公開（最大3ツール）** | |
| `glt_change` | `--write` |
| `glt_exec`、`glt_session` | `--allow-exec` |

例えば、`glt_tool` に `{"op":"head","args":["-n","5","README.md"]}` を渡すと、CLIの `glt head -n 5 README.md` に対応する。基本操作は専用のスキーマ、解析系は `args` を使う。バッチのジョブは正式な `op` と操作固有の引数で構成する（`batch`、`session`、`mcp`、`version`、`help` はバッチのジョブにできない）。

`--max-bytes` などの共通オプション、ページ継続、各結果の状態は[利用ガイド](usage.md)を参照する。
