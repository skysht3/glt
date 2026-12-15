# 追加操作と権限設定

[基本の使い方](usage.md)に続き、追加機能を説明する。
単発CLIでは共通オプションをコマンド名の前に置く。
MCPでは起動時に指定した権限が、その接続の全要求に適用される。

## 起動時に許可する操作

| 設定 | 追加される権限 |
|---|---|
| 指定なし | ルート内の読み取りとメモリ上の加工。MCPは基本12ツール（`glt_tool` と `glt_batch` を含む）。[コマンド一覧](commands.md)参照 |
| `--write` | 内蔵のファイル変更。MCPに `glt_change` を追加 |
| `--allow-exec git` | ホストのPATHから起動時に解決したプログラムを任意の引数で実行。MCPに `glt_exec` と `glt_session` を追加 |
| `--allow-exec name=/absolute/path` | 絶対パスのプログラムを指定名で許可。Windowsでは例として `--allow-exec "git=C:\Program Files\Git\cmd\git.exe"` |
| `--pass-env KEY` | 当該環境変数を子に渡し、内蔵の `env` などでも値を参照可能にする |
| `--allow-host` | ホスト名とルートの絶対パスを `hostname`、`pwd`、`realpath` に開示 |

`--allow-exec` と `--pass-env` は繰り返せる。
バッチでも同じ権限を適用する。
実行または変更を許した接続では、MCPに対してバッチを読み取り専用と宣言しない。

**外部実行を許可すると、そのプログラムはOSの権限で動く。**
`--write` がなくても外部プログラムは書き込み、別のプログラムの起動、外部通信ができる。
Gitの設定やフック、ビルドスクリプトなども含め、作業ディレクトリと呼び出し元を信頼できるか判断する。
必要ならOSや既存ハーネスで隔離し、ネットワークや読み書き先を制限する。
実行ファイルの名前解決後も、ファイルや親ディレクトリの差し替えを防ぐにはホスト側の権限管理が必要になる。
機密値は引数、出力、渡す環境に含めない。
GLTが保存しなくても、クライアントや実行先が記録する可能性がある。

## 外部プログラムを1回実行する

```sh
glt --allow-exec git --json exec -- git diff --stat
printf '{"a":42}\n' | glt --allow-exec jq exec --stdin -- jq -r .a
glt --allow-exec go --pass-env PATH --pass-env GOCACHE --pass-env GOPATH \
    --timeout 90s --json exec --compact -- go test ./...
```

CLIの `--` 以降、またはMCPの `args` 配列に、許可名と各引数を順に渡す。
作業場所は起動時のルートに固定する。
シェルを自動起動せず、引用符の再解釈、変数展開、パイプ処理を行わない。
Windowsは実行ファイルを `.exe` に限定する。
子に渡す環境は既定で空、Windowsでは `SystemRoot` を引き継ぐ。
許可した環境変数名はWindowsでは大文字と小文字を区別せず、Linuxでは区別する。
実行先はOSの既定動作で設定ファイルなどを読み得る。
ビルド用の例では、必要なキャッシュやPATHが環境変数として定義済みであることを想定する。
サブプロセスやツールチェーンが追加の変数を必要とする場合は用途に合わせて指定する。

`glt_exec` の例を示す。
`input` はUTF-8の標準入力で、渡し終えると閉じる。
CLIは `--stdin` で最大1 MiBを読み込む。
指定がなければ空入力で閉じる。
先頭の数行だけを読む子が残りの標準入力を受け取らずに終了したときは、パイプの閉鎖だけで終了状態を失敗に変えない。
子が入力全体を消費したことは保証しない。
他の入出力障害、回収失敗、中断や期限切れは報告する。

```json
{"args":["git","ls-files","--","*.go"],"timeout_ms":5000,"compact":false}
```

- `text` と `stderr` は各出力、`exit_code` は終了コード、`elapsed_ms` は起動から回収までのミリ秒。空の文字列や0ミリ秒は省略する。
- 非ゼロ終了は `exit`。単発CLIは子の終了コードを返す。タイムアウトは124、中断は130。バッチの非ゼロ終了は各ジョブの結果を確認する。
- `timeout_ms` は1～86,400,000。0または省略なら追加の期限なし。ホストの `--timeout` との早い方を使う。
- `events: "go-test"` は [Goテストイベント](analysis.md)を受信時に集約する。CLIでは `exec --events go-test -- PROGRAM ...` と指定し、`compact` とは併用できない。
- `compact` は各ストリームで完全に同じ連続行をまとめ、短くなる場合だけ追加回数を `[repeat xN]` で示す。`log` は保持できた範囲の行数、連続重複数、警告、エラー、Goテスト失敗行の件数を返す。
- 警告とエラーは大文字小文字を区別せず `warning:`、`error:` を含む行か、空白を挟んで各単語で始まる行を数える。失敗行は `--- FAIL:` で始まる行を数える。判定は目安で、実行の成否は終了状態で確認する。
- パイプは上限後も読み捨てて子の停止を防ぐ。通常は各ストリームの先頭を最低64 KiB、最大4 MiBのバッファ上限で受け、さらに返信予算に収める。`dropped_bytes` は受信時の破棄量と整形後に収まらなかった量の合計。`lossy` は不正なUTF-8の置換を示す。いずれも `truncated` を付ける。
- 外部出力には再開位置がない。失われた出力は保持しない。必要なら元のプログラムで対象を絞るか、安全に再実行できる場合だけ予算を増やして呼び直す。

## 処理をつなぐ

```sh
glt --allow-exec jq batch <<'JSON'
{"jobs":[
  {"op":"exec","id":"colors","args":["jq","-r",".[]"],"input":"[\"green\",\"blue\",\"green\"]","omit_text":true},
  {"op":"sort","id":"sorted","input_from":"colors","omit_text":true},
  {"op":"uniq","args":["-c"],"input_from":"sorted"}
]}
JSON
```

最後の本文は `1\tblue\n2\tgreen\n` になる。
`omit_text` は成功して省略のない本文を後続処理に渡した後、最終返信では `omitted_bytes` に置き換える。
他のジョブが `input_from` で参照する場合に限り、`omit_text: true` の本文を最終返信の割り当てとは別に、1件あたり最大1 MiBまで渡せる。
上限はJSONでエスケープする前のUTF-8バイト数である。
最後の受け取り先に渡す段階で結果から本文への参照を外す。
外部実行の標準エラーとエラー応答には通常の予算を適用する。
省略指定のない出力や、受け取り先のない出力にも通常の予算を適用する。

| フィールド | 意味 |
|---|---|
| `id` | 先頭が英数字かアンダースコア、以降は英数字、アンダースコア、ピリオド、ハイフンの64字以内 |
| `after` | 指定IDの全ジョブが成功したら実行する。`no_match` は成功に含める |
| `after_any` | 失敗を含め、指定IDの全ジョブの終了を待つ。要求自体の中断や期限切れは引き続き適用 |
| `input_from` | 1件の本文をフィルター、`data`、`md`、`impact`、`exec` または `tee` の入力にする。引数には展開しない |

IDの重複、未定義の参照、循環は実行前にバッチ全体で検出する。
各操作の引数や権限のエラーはそのジョブごとに扱う。
`input_from` は読み取り、本文を返す追加ツール、[解析操作](analysis.md)、`tee`、通常の `exec` が対象。
失敗、`incomplete`、切り詰め、変換損失、`exec` のログ集約、1 MiB超、構造化結果のみの場合は後続を `skipped` にする。
`files` や `search` の項目を暗黙に文字列化しない。
同時に実行できる組を順次処理し、返信の配列は要求順に保つ。
独立した処理間には順序の保証がない。
同じ場所への操作には依存を明示し、別クライアントとの同時変更も避ける。
バッチ全体のロールバックは行わない。

## 内蔵ツール

`glt_tool` の例は `{"op":"tail","args":["-n","5","README.md"]}`。
ファイルを読むフィルターは末尾のパスの代わりにCLIの `--stdin`、JSONの `input` またはバッチの `input_from` を使える。
フィルターの入力ファイルは4 MiB以下、改行数は20万未満、UTF-8でNULを含まないものに限る。
行単位の処理は通常LFにそろえ、末尾に改行を付ける。
`sort` と `uniq` はCRLFとLFを同じ行末として比較する。
LFが続かない末尾のCRは本文に含める。
`tr` と `compact` は元の改行を保持する。
`--offset N` または `--offset=N` は加工後の本文のバイト位置で、`next_offset` を使って再計算できる。

| CLIの例 | 対応する範囲 |
|---|---|
| `glt tail -n 20 f`、`glt head f`、`glt nl f` | 末尾、先頭（既定10行）、全行の1始まりの番号 |
| `glt outline f` | 宣言らしい行やMarkdown見出しを正規表現で抽出。構文解析は行わない |
| `glt sort -r f`、`glt uniq -c f` | UTF-8のバイト順、逆順指定、隣接する同じ行の件数 |
| `glt cut : 2 f`、`glt tr a b f`、`glt fold -w 80 f` | 1文字の区切りで第2列、1文字ずつの置換、Unicodeコードポイント数で折り返し |
| `glt compact f` | 同じ連続行を短縮 |
| `glt du dir` | 隠し項目も含め通常ファイルの論理バイト数を合計。ハードリンクはパスごとに数える |
| `glt sha512sum f` | SHA-512、SHA-384、SHA-256、互換用SHA-1とMD5。MCPの追加ハッシュは `glt_tool` の `args` にパス1個、バッチは `path` |
| `glt basename a/b`、`glt dirname a/b`、`glt realpath f` | OSのパス規則。`realpath` はルート相対で実在しリンクを通らない場合のみ |
| `glt echo hello`、`glt printf '%s%%' 50` | 空白連結と改行、または `%s` と `%%` に限定した書式 |
| `glt true`、`glt false`、`glt :`、`glt test -f f`、`glt '[' a = b ']'` | 真偽、存在 `-e`、通常ファイル `-f`、ディレクトリ `-d`、文字列 `=` と `!=`。偽は `false` で単発CLIは1 |
| `glt sleep 100ms`、`glt date`、`glt pwd` | 最大24時間のGo形式の時間指定、UTCのRFC3339、ルート名（既定は `.`） |
| `glt which git`、`glt env`、`glt printenv KEY`、`glt whoami`、`glt hostname` | 許可プログラムの位置、渡す環境のみ、USERかUSERNAMEの表示、許可時のホスト名。`whoami` は認証されたユーザーの確認には使えない |

CLIの別名は `rg` と `grep` が `search`、`fd` と `find` と `ls` が `files`、`cat` と `slice` が `read`。
オプション、既定の固定文字列検索、再帰列挙などはGLTの規則に従う。
JSONでは正式な操作名を使う。

## 変更を許可する場合

```sh
printf 'example\n' | glt --write tee --stdin new.txt
```

`glt_change` とバッチは `{"op":"tee","args":["new.txt"],"input":"example\n"}` の形式。
`mkdir DIR` は1階層を作成し、`touch FILE` は新規作成か通常ファイルの時刻更新を行う。
`cp SRC DST` は通常ファイルの本文のみをコピーする。
`mv SRC DST` は通常ファイルにハードリンクを作り、成功後に元の名前を削除する。
同じファイルシステムでリンクが許される必要があり、移動全体は不可分ではない。
`cp`、`mv`、`tee` は既存の宛先を上書きしない。
`exists` は宛先の衝突、`partial` は宛先作成後の失敗を表す。
部分ファイルや両方の名前が残り得るので、再試行前に確認する。
`rm PATH` は指定した名前だけを削除する。
空ディレクトリも対象で、再帰削除やごみ箱への移動は行わない。

## セッション

`glt --allow-exec cat session` の標準入力に1行ずつ送る例を示す。
MCPでは `glt_session` を使い、実際に返った `handle` を次に渡す。

```jsonl
{"action":"start","args":["cat"],"timeout_ms":30000}
{"action":"write","handle":1,"input":"hello\n","wait_for":"hello","wait_ms":1000}
{"action":"write","handle":1,"eof":true}
{"action":"read","handle":1,"wait_ms":1000}
{"action":"list"}
{"action":"kill","handle":1}
```

1接続8件までで、終了後も `kill` で解放するまでハンドルが残る。
`list` はハンドル一覧だけを返す。
寿命は既定5分、最長24時間で、`--timeout` は個別の呼び出しを制限する。
標準入出力はパイプであり、疑似端末ではない。
各応答で未読データを取り出し、`more` があれば続けて読む。
出力のJSONエスケープ後の長さを使い、標準出力と標準エラーで返信の空きを融通する。
既定の予算では片方だけに通常のASCIIテキストがある場合、1回に最大65,216 Bを返す。
空なら `wait_ms` まで待てる。
`wait_for` は未読ストリームに対するGo正規表現で、合致すれば `matched` が付く。
待ち時間終了とプロセスの終了は別で、後者は `exit_code` で判別する。
`wait_for` を指定したときは `wait_status` を確認する。

| 値 | 意味 |
|---|---|
| `matched` | 未読の標準出力または標準エラーに一致。該当箇所が次のページにある場合もある |
| `unmatched` | 待ち時間内に一致を観測できなかった。待ち時間0なら即時判定 |
| `exited` | 終了までに未読部分で一致を観測できなかった |
| `buffer_full` | 受信枠が満杯になり、待機を先に終了した。出力を読み進める |
| `overflow` | 破棄されたデータがあり、一致の有無を確定できない |

条件は各要求の時点の未読データに対して照合する。
別の応答で既に取り出した文字列をまたぐ照合や、破棄後の復元はできない。
`matched` がなくても `overflow` や `buffer_full` を条件不成立とみなさない。
同じハンドルには順に要求する。
受信上限は各ストリーム64 KiB～1 MiBで、満杯の間は新しい出力を捨てる。
`kill` は停止と解放を行い、正常に停止すれば `stopped` を返す。
解放時に残った未読データは破棄する。
接続を閉じると残ったプロセスも終了させる。
