# GLTの使い方

[導入手順](../README.md)で作成した実行ファイルを使う。
以下ではPATHが通っている場合の名前を `glt` と表記する。
全コマンドの概要とMCPの対応は[コマンドリファレンス](commands.md)を参照。

## 展開前に配布元とビルド元を確認する

v1.3.1以降は、最新版のGitHub CLI（`gh auth login` 済み）で検証できます。例はLinux x64です。使う版とファイル名に置き換えてください。

```sh
gh release verify v1.3.1 -R skysht3/glt
gh release verify-asset v1.3.1 glt-linux-amd64.zip -R skysht3/glt
gh attestation verify glt-linux-amd64.zip --repo skysht3/glt --source-ref refs/tags/v1.3.1 --signer-workflow skysht3/glt/.github/workflows/verify.yml
```

最初の2行はGitHubのRelease Attestationで、公開時に固定されたタグ・コミットと、そのリリースに添付したファイルを確認します。最後の行はBuild Provenanceで、公開リポジトリの指定タグとビルドWorkflowを確認します。ファイル名を `SHA256SUMS` に替えるとチェックサム一覧も同じ方法で確認できます。検証に失敗した場合は展開・実行を中止してください。過去の版では従来のSHA-256照合を利用できます。

この検証の対象はReleasesの配布用ZIPと `SHA256SUMS` です。GitHubが作るソースアーカイブや展開後の実行ファイルは対象外です。チェックサムを手元に保存しておく必要はありません。証明は出所と内容の一致を確認するもので、プログラム自体の安全性までは保証しません。

## 必要な説明を選ぶ

初めは `glt help`、目的が決まったら `glt help search` のように指定する。T1〜T3は説明の深さを示す。どの段階からでも参照でき、権限やツールの有効化には影響しない。

| 目的 | トピック | 例 |
|---|---|---|
| T1 日常操作 | `start`（省略可） | ファイルを探し、読んで変換する |
| T2 複数条件の検索・解析・連携 | `search`、`analyze`、`batch` | 判断の根拠がある節を読み直す、呼び出し元を探す、複数ログをまとめる |
| T3 詳細仕様・実行条件 | `limits`、`safety` | 途中から再開する、キャッシュや外部実行の条件を確認する |

`glt --json help` の `topics` から選び、たとえば `glt --json help batch` でその説明だけを取得する。全体の構文は `glt --help` または `glt help all`。書き込みには `--write` が必要で、外部実行を許可したプログラムはルート外にもOS権限でアクセスできる。

MCPでは `resources/read` に `{"uri":"glt://help/start"}` を渡し、必要に応じ `glt://help/search` や `glt://help/limits` を読む。リソースの本文はCLIと同じJSON。利用可能なツールと引数は従来どおり `tools/list` で確認する。ツール定義を一括で読み込むクライアントでは、その初期転送量は減らない。リソース未対応の場合も各ツールとCLIはそのまま使える。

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
| `search` / `glt_search` | filesと同じ引数に加え、必須の `patterns`、任意で `regex` `ignore_case` `count` `before` `after_lines` `chars` `field` `format` `all` `sections` `split` `each` `skip_invalid` | 一致行、前後行、または一致箇所の文字抜粋を返す |
| `wc` / `glt_wc` | `path` | LF数、ASCII空白で分けた語数、バイト数。末尾に改行のない最終行はLF数に入らない |
| `stat` / `glt_stat` | `path` | ファイルまたはディレクトリの種別、OSが返すサイズ、更新時刻（UTC） |
| `sha256sum` / `glt_sha256sum` | `path` | ファイル内容のSHA-256。バイナリも対象 |
| `csv` / `glt_csv` | `args`、任意で `offset` | [CSV照合](analysis.md)は `compare --key ID [--lines] LEFT RIGHT`。2ファイル専用 |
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
先頭の一致に文脈を付けられない場合は `line` と `text` に戻る。行全体が入らない場合は最初の一致を中心に抜粋し、`clipped` と `span` を返す。
足りない範囲は `read` で取得する。

### 一致箇所を文字単位で取得する

```sh
glt --json search --chars 12 --limit 10 '判断' notes.md
glt --json search --field /message/text --chars 12 '判断' records.jsonl
```

MCPでは `chars`、`field`、`format` を `glt_search` に渡す。`chars` は一致の左右それぞれに付けるUnicodeコードポイント数で、0〜4096。0は一致部分のみ。結合文字列や絵文字の表示幅は数えない。`chars` 指定時はGo正規表現と同じ規則で重ならない一致ごとに返し、同じ行の複数の一致もページングできる。文脈が重なると同じ文字が返る場合がある。固定文字列が既定で、複数パターンが同じ位置から始まる場合は指定順を優先する。

`span.match_bytes` は一致、`span.text_bytes` は返信の `text` の範囲。どちらもUTF-8の0始まり・終端を含まない2要素配列。通常のテキスト検索ではファイル先頭からの絶対位置で、直前のLF・CRLFも数える。たとえば `text_bytes[0]` を `glt read --offset N FILE` に渡すと、抜粋の冒頭から読み直せる。行番号は1始まり。通常検索の短い行は従来の形式で返し、出力予算で抜粋に切り替わった場合にも `span` が付く。

`clipped` はテキストが行・値全体の一部であること、`span.match_clipped` は一致自体が予算を超え、表示が途中までであることを示す。位置情報と一致の先頭の1コードポイントも入らない場合は `limit` を返す。明示的な抜粋検索は1行または1値につき4,096一致まで。それを超えると `incomplete` と `match_limit` で知らせる。`limit` と `next_offset` は抜粋検索では一致数で数える。行文脈を同時に調べたい場合は下のバッチ例を使う。

### 構造化ファイルのフィールド検索

平文ではJSON・YAML・TOMLは `path:/field:text`、JSONLは `path:line:/field:text`。抜粋時は標準エラーに `clipped` が出る。

`--field` は `data` と同じJSON Pointer。空ポインターでルート値を指定できる。対象は明示した1ファイルの文字列値で、欠落、null、その他の型は読み飛ばす。JSONLでは各レコードに対して同じポインターを適用する。JSON・YAML・TOMLでは文書ルートに適用し、配列要素も明示的な添字で選べる。拡張子と形式が異なる場合は `--format json|jsonl|yaml|toml` を指定する。

エスケープをデコードした後で照合する。`span.field` がある場合、両バイト範囲はデコード済みの値の先頭が基準。原文を直接seekするための位置としては使えない。JSONLの `line` は1始まりの物理レコード行。文書全体を解析する形式では行番号を返さない。値全体の取得には `data --pick` を使える。JSONLでは `/<レコード行番号−1>/...` を指定する（`data` の入力上限内）。

`chars` 省略時は前後48コードポイント。 `--count` は一致したレコードまたは文書の件数になり、`chars` は併用できない。`before`・`after_lines` は原文行の検索で使う。JSONLは1行ずつ検証し、1レコードの入力上限は1 MiB。JSONは4 MiB、YAML・TOMLは1 MiBまで。既定では壊れたレコードや重複キーを含むファイルについては検出済みの一致も破棄し、失敗と理由を返す。

### 同じ行・フィールド・Markdown節に全パターンがあるか調べる

```sh
glt --json search --field /text --chars 0 日本 records.jsonl
glt --json search --all --field /text --chars 8 採用 判断 records.jsonl
glt --json search --all --sections --chars 8 採用 判断 decisions.md
glt --json search --all -e 採用 -e 判断
```

1つ目の例では、`"text":"日本"` と `"text":"\u65e5\u672c"` の両方が一致し、JSONLの物理行番号を返す。`metadata` などの別フィールドは対象外。

`--all`（MCP・batchの `all: true`）は、全パターンが同じ行・デコード済みフィールド値・Markdown節にある場合に、その単位を1件として返す。出現順は問わない。CLIの位置引数で複数パターンを指定する場合は、最後に検索起点を置く。既定の起点を使う場合や、引数の意味を明示したい場合は `-e` を繰り返す。ページ順は入力順。各単位で全パターンの一致を含む最短のUTF-8バイト範囲を選び、同じ長さなら原文で先の範囲を優先する。1パターンあたり最初の4,096個の非重複一致から選ぶ。それを超える場合は `span.proximity_limited` が立ち、一致判定は成立しているが抜粋が最短とは限らない。

`--sections`（`sections: true`）は明示した1つのMarkdownファイルを見出しで区切り、見出し行から次の見出しの直前までの原文を検索する。見出し階層にかかわらず節を区切り、最初の見出しより前は対象外。コードフェンス内の見出し風の行は境界にならない。節に含まれるコードやリンクも原文の一部として検索する。`line` は節の見出し行、`span.section` は `md --section` で使える識別子。ピンポイントの再読は `span.text_bytes` から行える。

`--all` または `--sections` では `--chars` を省略すると前後48コードポイントを使う。`--count`、`--limit`、`next_offset` は選択した単位（行・値・節）の件数で数える。行単位AND検索から前後行も取得する場合は、バッチで `hits_from` を使う。

### 離れた一致・配列・破損JSONLを調べる（v1.2.0）

```sh
glt --json search --all --split --chars 20 --field /text 採用 撤回 records.jsonl
glt --json search --all --split --chars 8 --sections 採用 撤回 decisions.md
glt --json search --all --field /message/content --each /text 根拠 上限 parts.jsonl
glt --json search --skip-invalid --field /text 上限 records.jsonl
```

MCP の `glt_search` と batch でも `"split":true`、`"each":"/text"`、`"skip_invalid":true` を使える。いずれも省略時は従来どおり。

| 確認したいこと | 使う指定 | 結果の読み方 |
|---|---|---|
| 離れた語の周囲だけ読みたい | `--all --split` | `fragments` を確認。正反対の記述が間にないか判断するには、`gap_before` が示す省略区間を原文で読む |
| 同じレコードの複数の配列要素から根拠を得たい | `--all --field ... --each ...` | 各語の初回一致と具体的なポインターを確認。続く要素に訂正があり得る場合は元のレコードを読む |
| 壊れた行を飛ばして有効なJSONLを調べたい | `--skip-invalid --field ...` | CLI終了値2でも標準出力に一致があり得る。`incomplete`、`skipped`、`issues[].line` を確認 |

- `--all --split` は最短範囲を選んだ各パターンの一致に前後の文脈を付け、重なるか隣り合う抜粋を統合する。行・値・節ごとに一つの item 内の `fragments` にまとめる。返信予算が小さいと文脈を縮める。全語の根拠が入らない場合はその単位を次ページに送り、先頭の単位でも入らなければ `limit` を返す。`--count` との併用は不可。
- 各断片の `text_bytes` は抜粋、`matches` は一致ごとの範囲の配列。どちらも UTF-8 バイト、0始まり、終端を含まない。`field` があれば復号した文字列の先頭、なければファイル先頭が基準。節では `section` も返す。`clipped` は値・節・行の一部のみ表示した印。`gap_before` は同じ値・節・行の直前の断片から省いたバイト数。省略区間は前の終端から次の開始まで。間にある訂正は抜粋に出ないことがある。
- `--all --field /message/content --each /text` は、同一レコード内の配列要素ごとに `/text` を解決し、文字列だけを対象に全語を探す。文字列配列なら `--each ''`。句や正規表現は各文字列の中で照合する。各語の最初の一致だけを配列順に採用し、`--split` 省略時も断片で返す。後続の要素にある撤回まで表示した保証はない。件数、ページングはレコード単位。JSON・YAML・TOML は文書単位。
- 例えば1行目の `{"message":{"content":[{"text":"🙂\n根拠"},{"text":"上限3回"}]}}` の「根拠」は `/message/content/0/text` の `[5,11)`。復号後の絵文字4バイトと改行1バイトを数える。判断前に `glt read --from 1 --to 1 parts.jsonl` で元レコードを確認する。JSONL全体が有効で入力上限内なら `glt data --get /0/message/content/0/text parts.jsonl` で値も確認できる。
- `--skip-invalid` は JSONL のフィールド検索専用。途中・末尾を問わず JSON 構文不正の行を飛ばし、原因が書きかけかどうかは推定しない。末尾に改行がなくても有効な行は読む。件数は `skipped`、元の物理行番号は `issues[].line`（先頭8件まで、予算により減る）。一致ゼロでも `incomplete:true`、通常は `status:"incomplete"`、CLI終了値2。出力上限エラーは優先。重複キー、不正UTF-8、入力制限超過などは従来どおり失敗する。追記・修正後は先頭から検索し直す。

#### 抜粋から判断する前に（v1.3.0）

`notes.md:7` の「公開を承認」と「配布の予定」の間に `bytes omitted` があれば、「訂正：公開を撤回」が隠れているかもしれない。`glt read --from 7 --to 7 notes.md` で同じ行を確認する。JSONLなら同じ方法で元のレコードを読む。複数行にまたがるMarkdownの節は `glt md --section SLUG notes.md` で開く。結果に続きがあれば `--offset` で辿る。

#### 部分結果をシェルで受け取る（v1.3.0）

`--skip-invalid` で一致が返っても、不正行があれば終了値は通常2。ファイルが存在しない場合なども2になる。`glt ... | wc -l` では後段の終了値しか見えない場合がある。次の例では Bash の `set -e` 下でも先に終了値と出力を保存し、jq で検索結果の種類を確認する。

```bash
(
rc=0
result=$(glt --json search --skip-invalid --field /text 公開 logs.jsonl) || rc=$?
case "$rc" in
  0|1) printf '%s\n' "$result"; exit "$rc" ;;
  2) if printf '%s\n' "$result" | jq -e '.status == "incomplete" and .incomplete == true' >/dev/null; then
       printf '%s\n' "$result" | jq '{items, skipped, issues, truncated, next_offset}'
       echo '部分結果。省いた行を確認し、修復後に再検索してください' >&2
     else
       printf '%s\n' "$result" >&2
     fi
     exit 2 ;;
  *) printf '%s\n' "$result" >&2; exit "$rc" ;;
esac
)
```

一致がゼロでも、不正行があれば全体について「該当なし」とは判断できない。この例では部分結果を表示しても成功扱いにしない。

### 不完全な検索結果の読み方

```json
{"op":"search","status":"incomplete","incomplete":true,"count":2,"skipped":1,"issues":[{"path":"sub/b","reason":"invalid_utf8"}],"error":"some paths could not be processed"}
```

- `incomplete: true` は検索範囲または一致候補の一部を処理できなかったことを示す。原因は `issues` や `match_limit` で確認する。上の2件は検査を完了したファイルだけの一致行数である。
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

### バッチで検索結果の前後行を読む

```json
{
  "jobs": [
    {"op":"search","id":"found","patterns":["判断"],"glob":"*.md","chars":12,"limit":10,"omit_items":true},
    {"op":"read","hits_from":"found","before":1,"after_lines":2}
  ]
}
```

`hits_from` は同じバッチのテキスト検索IDを指定する。検索が返したページの位置を使い、各ファイルの重なる範囲と隣接範囲をまとめて読み直す。行番号やパスをモデルから再入力する必要がない。ファイルやパターンが先に分かっていて前後行だけ欲しい場合は、`search --before/--after` で一度に取得できる。`hits_from` の入力には行単位のテキスト検索を指定する。フィールドは `data --pick`、Markdown節は `md --section` で取得できる。

予算不足で読み直しが1件も入らない場合は `limit` となり、元の検索項目が残る。読み直しの `items` は連続する行を `path`、開始 `line`、`lines` として返す。長い行の抜粋がある場合は `context_omitted`、予算で残りの範囲が入らなかった場合は `truncated` を確認する。読み直し側は独自の続き位置を発行しない。元検索のページを小さくするか、返信予算を増やす。未検査や次ページの結果は元の検索結果で確認する。検索と再読の間に編集された場合、行や範囲が変わり得るため、内容の一致には安定した入力を使う。

`omit_items` は検索・再読ともに完了し、必要な文脈を返せた場合に検索の `items` を省略し、代わりに `items_omitted` に件数を返す。既存の `omit_text` と同様に最終応答を小さくする指定で、内部の検索予算は維持する。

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
