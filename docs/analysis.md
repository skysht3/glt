# GLTで原文から必要な情報を取り出す

GLTのCLI、MCP、バッチは同じ解析処理を使う。
検索と前後行の統合は[基本操作](usage.md)、外部プログラムの許可とバッチの依存指定は[追加操作](operations.md)を参照。

## 入力と結果

`data`、`csv`、`md`、`code`、`impact` は既定の読み取り権限で使える。
CLIでは `--json` や `--root` を操作名の前、`--stdin`（対応する操作のみ）と `--offset N` を操作名の直後、解析オプションをパスの前に置く。
パスは許可ルートからの相対指定で、ファイルはUTF-8が対象となる。
標準入力は最大1 MiB。
MCPでは操作名に `glt_` を付け、解析オプションとパスを文字列配列 `args`、本文を `input`、再開位置を `offset` に渡す。

```json
{"args":["--get","/server/port","--size","/routes","config.yaml"]}
```

通常表示の本文は `--json`、MCP、バッチの結果の `text` に対応する。
MCPではまずテキストブロック内の結果JSONを読み取る。
`truncated` と `next_offset` があれば同じ条件で続きのバイト位置を指定し、`text` を連結してから本文を解釈する。
再実行時に入力が変わるとページがずれる。
解析結果が内部上限を超えた場合は対象を絞り込む。
`status: "ok"` でも `warning` や `incomplete` がある場合は、それぞれ変換の制約、情報の不足を確認する。

## 設定の抽出、比較、変換

```sh
glt data --get /server/port --size /routes config.yaml
glt data --get /0/id --get /1/name records.jsonl
glt data --pick /routes --to jsonl config.json
glt data --compare new.toml old.yaml
glt data --hash config.json
printf '{"a":9007199254740993}\n' | glt data --stdin --to yaml
```

- 拡張子 `.jsonl` と `.ndjson` はJSONL、`.yml` と `.yaml` はYAML、`.toml` はTOML、それ以外と標準入力はJSONとして読む。`--format json|jsonl|yaml|toml` で指定できる。
- 位置はJSON Pointerで指定する。空文字列は全体、`/a~1b/~0` はキー `a/b` の下の `~` を表す。配列は0始まり。ポインターは4,096 B、96段まで。
- `--get` と `--size` は合わせて32件まで。要求順の配列で `pointer`、`type`、取得した `value` または `size` を返す。欠落は `missing`、明示的なnullは `null`。件数はオブジェクトのキー数、配列の要素数、文字列のUnicodeコードポイント数で、他の値のサイズはnullとなる。
- `--pick` は指定部分だけを返し、欠落は失敗とする。`--to` と併用すると中間JSONの書き出しを省ける。対象形式は入力と同じ4種類。
- 既定出力はキーをソートした空白なしのJSONと末尾LF。`--hash` は末尾LFを除くGoの `encoding/json` 出力のSHA-256。文字列のUnicode正規化はしない。数値の表記は意味を持ち、JSONの `1`、`1.0`、`1e0` は区別する。RFC 8785準拠や他システムのハッシュとの一致は保証しない。
- `--compare NEW OLD` はOLDからNEWへの差を `pointer` と `kind`（`added`、`removed`、`changed`）で返す。配列は添字で比較し、項目の移動は推定しない。上限は4,096差分で、長いパスの累計にも上限がある。

| 形式 | 入力と変換の制約 |
| --- | --- |
| JSON / JSONL | ファイルは4 MiB、深さ96、25万ノードまで。未選択部分を含め重複キー、不正なUnicode、文法違反を拒否。JSONLは1行1値で空行不可、全体を配列として扱う。JSONL出力には配列が必要 |
| YAML | 1 MiB、単一文書、深さ96、10万値まで。文字列キー、JSONで表せるスカラーと配列・マップを扱う。別名参照、マージキー、日時型、非対応タグや数値表記は拒否。日時を文字列として扱う場合は引用する |
| TOML | 1 MiB、深さと点区切りキーは96、構文要素は10万まで。出力のルートはオブジェクト。null、日時型、非有限数、整数範囲外の値や精度が失われる浮動小数点数は失敗。基数や小数表記は読み取り時に正規化される |

YAML・TOMLのコメント、レイアウト、キー順は保持しない。
この点はYAML・TOML入力の全体出力と `--to` による変換時に `warning` で通知する。
値の抽出だけを行う `--get`、`--size`、`--pick` や比較・ハッシュには付かない。
YAML・TOML・JSONLへの変換は再読込して値、型、数値表現を照合し、違えば失敗する。
このため値が近くても表記が変わる変換を拒否することがある。
JSON形式の解析結果は最大8 MiB、他形式の変換出力は最大4 MiBで、再読込する形式の入力上限も適用する。
複雑な式や集計は必要に応じて許可した外部jqを使う。

## 2つのCSVを指定列で照合する

申込一覧と受付一覧を `ID` 列で照合し、片側にしかないキー、重複、欠損を確認する。行順による比較や名簿の書き換えは行わない。

```sh
glt csv compare --key ID applications.csv checkins.csv
glt csv compare --key ID --lines applications.csv checkins.csv
```

集計後に行番号を調べるには、2つのファイル名の後ろに `--lines` を追加できる。CLI、MCP の `glt_csv`、バッチの `args` で共通。末尾で使える表記は `--lines` のみで、前置の指定（`--lines=false` を含む）とは併用できない。オプション終了記号 `--` を使う場合は、その前に `--lines` を指定する。列名や右側のファイル名が `--` の場合は末尾指定を使える。

MCPの `glt_csv` には `{"args":["compare","--key","ID","--lines","applications.csv","checkins.csv"]}` を渡す。バッチでは同じ `args` を `op: "csv"` のジョブに渡す。許可ルート内の2ファイル専用で、標準入力や `input` は使わない。

両ファイルのヘッダーが1行目で、左の申込が `A01, A02, A02`、右の受付が `A01, A03` の場合、集計は次のとおり。`--json`、MCP、バッチではこのJSONが結果の `text` に入る。

```json
{
  "matched_keys": 1,
  "review_keys": 2,
  "left": {"rows": 3, "only_keys": 1, "duplicate_keys": 1, "missing_rows": 0, "review_rows": 2},
  "right": {"rows": 2, "only_keys": 1, "duplicate_keys": 0, "missing_rows": 0, "review_rows": 1}
}
```

- `matched_keys` は両側にある非空キーの数で、重複のあるキーも含む。`only_keys` はその側だけにあるキーの数、`duplicate_keys` はその側に複数行あるキーの数。
- `review_keys` は片側のみ、またはどちらかで重複した非空キーの種類数。例の `A02` は左だけにあるうえ左で重複するが、確認対象としては1キーなので、カテゴリの件数を足さない。
- `rows` はヘッダーを除くデータレコード数、`missing_rows` はキーが空のデータレコード数。`review_rows` は確認対象キーに対応するその側の全レコードと、空キーのレコードを合わせた数。例では左右を合わせて2キー・3データレコードを確認する。

両側の `only_keys` が0でも重複や欠損が残ることがある。たとえば左に `001` が2件、右に1件、さらに両側に空キーが1件ずつあれば、`matched_keys` は1、確認するのは左3行・右2行。確認対象の有無は左右の `review_rows` で判断する。キー以外の列の差は判定しない。

キー値や他のセル値は出力しない。`--lines` を付けた場合だけ、確認位置として `"lines":[{"left":[3,4],"right":[]},{"left":[],"right":[3]}]` を追加する。キーの明細は左から右へ走査した初出順。空キーはキー同士で照合せず、1レコードずつ `"missing":true` の別項目にする。行番号は引用符内で改行するレコードも含め、レコードが始まる物理行を1始まりで示す。

標準のGo `encoding/csv` で読み、先頭のBOMを取り除き、空行は無視する。キーは完全一致で、空文字だけを欠損とする。`001` と `1` は別のキーで、前後の空白を除去しない。指定したヘッダーがない、複数ある、データの列数が揃わない、NULがある、CSVの構文が不正、いずれかの場合は失敗する。上限は各ファイル4 MiB、5万データレコード、カンマ総数20万（引用符内も含む）。引用符内のCRLFはLFに変換して比較する。1列だけのCSVで空キーを表すには空行ではなく `""` を使う。

集計を確定するのは両ファイルを読み切った後。入力不備や上限による失敗は「差異なし」ではない。出力だけがページに収まらない場合は `truncated` と `next_offset` を確認し、同じ未変更の2ファイルと引数で続きを取得する。CLIでは `glt csv compare --offset N --key ID applications.csv checkins.csv`（従来の `glt csv --offset N compare ...` も可）、MCPとバッチでは `args` とは別に `offset` を指定する。各ページの `text` を連結してからJSONを読む。

ページごとに両ファイルを再読して全件照合する。小さい出力枠で全明細を集めると、ページ数に比例して照合回数が増える。最初は `--lines` を外して件数を調べ、明細が多いときは可能な範囲で `--max-bytes` を増やす。行番号はレコードの開始位置なので、引用符内に改行がある場合は `glt read --from 3 --to 6 applications.csv` のように後続行も読み、必要に応じて範囲を広げる。

照合の終了値0は差異の有無を表さず、出力の完了も保証しない。例えば次の例では、出力が途中なら内側のJSONを解析せず、確認対象がある場合と区別する。

```sh
glt --json csv compare --key ID applications.csv checkins.csv |
  jq -e 'if .status != "ok" or .truncated then error("check status and next_offset")
         else .text | fromjson | (.left.review_rows == 0 and .right.review_rows == 0) end'
```

## Markdownの構造とリンク

```sh
glt md README.md
glt md --section build-and-try README.md
glt md --blocks README.md
glt md --links README.md
glt md --check README.md
```

既定では見出しのタイトル、`slug`、レベル、先頭行を返す。
`--section` は一覧の `slug` で指定し、該当見出しから次の同階層以上の見出しの直前までを原文のまま返す。
英字等を小文字化し、文字・数字・ハイフン・下線を保持し、空白をハイフンに変える。
空なら `section`、重複時は `-1` 以降の連番を付ける。
GitHub等と異なる場合がある。
`--blocks` はコードブロックの本文と取得できた言語・本文開始行、`--links` はMarkdownのリンクと画像参照を返す。
HTML内のリンクや暗黙のURLを網羅しない。

`--check` は相対リンク先の通常ファイルと見出しを調べる。
`ok`、`unknown_anchor`、`unavailable`、`outside`、`invalid`、`external`、`unchecked` を各項目に返す。
絶対URLなどはアクセスしない。
対象文書は1 MiBまで。追加の検査は文書内の出現順で最大32パス、読み込む本文は計4 MiBまで。
正規化した相対パスが同じなら、画像・通常リンク・見出し指定をまとめて1回だけ開く。存在しないパスも1件と数える。
見出し指定がある場合だけ本文を解析し、同じパスの通常リンクはファイルの存在で判定する。
そのため通常リンクは `ok` でも見出し指定は `unavailable` や `unknown_anchor` になる場合がある。
上限到達後の新しいリンク先は `unchecked` となり、検査済みパスや同一文書内の参照には判定結果を返す。
Windowsの相対パスではバックスラッシュも区切りとして扱う。LinuxではGLTの既存のパス制約によりバックスラッシュを含む名前を受け付けない。
OS間で共有する文書は `/` 区切りを推奨する。
リンク検査の未確認項目は各 `status` で判断する。

## コードの位置と関係を調べる

```sh
glt code --symbol Engine internal/core
glt code --body graph.resolve internal/core
glt code --refs graph.resolve --depth 2 internal/core
glt code --calls graph.query internal/core
glt code --route graph.query,graph.resolve --mermaid internal/core
glt code --imports internal/core
```

既定の対象は `.` で、1ファイルも指定できる。
宣言一覧の `id` は `path#name@line`。同名があれば `--symbol` で候補を取得し、他の操作には完全なIDを渡す。
`line` と `end` は1始まり、両端を含む。
`signature` は最大512 B相当のプレビューで、必要なら `--body` で原文を取る。
`--refs` は参照・呼び出しの逆方向、`--calls` は呼び出しの順方向を幅優先で調べる。
`--depth` はこの2操作で1〜32、既定1。
`--route A,B` は32段以内の最短の呼び出し経路を1件返す。
`--imports` はソース上の依存記述を返す。
`--mermaid` は本文取得以外で使用でき、関係種別と根拠を付けた図のソースを出力する。
対象を絞らない場合は全宣言と全関係を使う。
選択宣言と辺は各2,048件まで。表示名は安全な文字に限定するため、厳密な位置はJSONで確認する。

| 根拠 `basis` | 読み方 |
| --- | --- |
| `syntax` | Go構文木にある宣言、メソッド、型、変数、定数、import |
| `static` | 同じディレクトリ・同じGoパッケージで型検査が識別した宣言への参照・呼び出し。実行時の到達保証はない |
| `lexical` | TypeScript、JavaScript（TSX・JSXを含む）、Rust、Pythonの行・字句に基づく宣言、import等 |
| `candidate` | 同名候補。TSとJSは相互に検索する。別名、スコープ、動的呼び出し、複雑な文字列、マクロや複数行構文で誤検出・見落としがあり得る |
| `external_candidate` | 指定した外部解析結果。申告された確度は引き継がない |

解析対象を実行せず、Goの外部パッケージ読み込みやビルド条件の選別を行わない。
外部import、OS別の同名宣言などがあると `go_partial_types` が出ることがある。
Goで型を解決できない `f.Close()` は、`f` が実際には `*os.File` でも、ローカルの `Engine.Close` が同名の `candidate` として現れ得る。
TS・JSの複数行に分かれた `import { … } from …` も抽出されないことがある。
`partial`、`diagnostics`、最初の `issues`、`unresolved` を確認する。
未解決数は解決できなかった呼び出し等の集計で、欠落の総数を保証しない。
候補を含む経路は推定であり、結果が空でも関係の不存在は確定しない。

走査中のドット項目と `node_modules`、`target`、`vendor` ディレクトリを除外する。
Gitの無視規則は解釈しない。
対象は1ファイル1 MiB、合計8 MiB、2,048ファイル、2万宣言、8万関係、1.6万importまで。
Go以外の字句解析は1行64 KiBまで。上限に達した場合は範囲を狭める。

`--edges FILE` で次の形のJSONを明示的に読み込める。
`version` は同じ対象の `code` が返した値、`from` と `to` は既存ID、`line` は呼び出し元の宣言内、`kind` は `call` または `ref` を指定する。
1 MiB、4,096件まで。版や端点の不一致は失敗する。

```json
{"version":"<version>","edges":[{"from":"a.go#A@2","to":"b.go#B@3","line":2,"kind":"call"}]}
```

`glt --code-cache mcp` は同一接続で最新の対象グラフ1件を再利用する。
既定は無効。毎回パスと内容を再読込して版を確認する。
同時編集を固定する機能はない。
同じ時点の結果が必要な場合は変更のない作業ツリーで実行する。

## Git差分から変更影響の候補を得る

```sh
glt --allow-exec git batch <<'JSON'
{"jobs":[
  {"op":"exec","id":"patch","omit_text":true,"args":["git","diff","--no-color","--no-ext-diff","--no-textconv","-U0","HEAD","--","internal"]},
  {"op":"impact","input_from":"patch"}
]}
JSON
```

Gitへの許可は任意のGit引数に及ぶ。
信頼できる作業ツリーと利用者に限る。
許可しない場合は既存の差分を `glt impact --diff changes.patch` で解析できる。
差分は1 MiB以内のunified diffとし、`a/` と `b/` を除いたパスを各ツリー起点からの相対指定に合わせる。
空差分、バイナリ差分、不完全なハンクは受け付けない。
既定の比較では未追跡ファイルはGitの差分に含まれない。

`glt impact --diff changes.patch --old before now` ではあらかじめ用意した両ツリーの版と変更行を別々に照合する。
`version` と `old_version` は対象パスと解析入力から作る識別値で、GitコミットIDとは異なる。
削除は旧側、追加は新側で扱う。
改名情報は `other_path` に残す。改名だけのレコードはファイル単位で扱う。
`mapped` は変更行と宣言範囲の重なり、`no_declaration` は範囲外を表す。
旧版なしは `no_old_tree`、対象外は `unavailable`、行の不一致は `content_mismatch` となる。
各区間の直接参照は原文の位置ごとに128件まで残し、さらに参照があるときはその区間の `state` が `relation_limit` になる。
テスト候補は宣言ID単位、import候補はファイル単位で区間ごとに初出順にまとめる。
import候補は64ファイルまで。いずれかの上限による省略があると本文に `partial`、結果に `incomplete` が付く。
行末の改行だけで次の空行が存在するとは扱わない。
名前による依存元とテスト候補は確認の起点で、テストの網羅性は保証しない。
差分の適用や旧版の自動取得はしない。

## Goテストのログを受信時に集約する

```sh
glt --allow-exec cat --json exec --events go-test -- cat test.jsonl
```

例はLinuxで既存の `go test -json` 出力を再生する。
実際にテストを起動する場合は信頼できるコードに限り、[外部実行の設定](operations.md)でGoと必要な環境を許可する。
MCPでは `glt_exec` の `events` に `go-test` を指定する。
stdoutを受信中に処理し、stderrと実際の `exit_code` は独立して返す。
子が正常終了し、集約だけが不完全な場合、単発の `exec` は終了コード0を保持する。
`search` の `status: "incomplete"` は終了コード2になる。イベント集約では必ず `incomplete` も確認する。
`pass`、`fail`、`skip` はパッケージと個別テスト等の終了イベント数を含む。
`warnings` は出力中の `warning:` や先頭の `warn ` を数えるヒューリスティックである。

最大512キーごとに直近約1,400 Bを保持し、失敗後の出力イベントも最大2件拾う。
後続出力は別のテストの可能性があるので表示されたキーを確認する。
失敗とその他の詳細には各24 KiBの枠がある。
失敗・未終了の詳細に完全に収まった同じイベントは一般診断に重ねて表示しない。
別のイベントで同じ文面が出た場合はそれぞれ残す。
64 KiB超の行、未知イベント、未終了、詳細の省略等は `unknown`、`unfinished`、`omitted`、`incomplete` で判断する。
さらに最終返信の `truncated` にも注意する。
正常ログの全文は残らない。全文が必要なら集約を外して元の出力を参照する。
集約された本文を `input_from` の供給元にはできない。
