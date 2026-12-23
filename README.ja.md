<img src="logo.png" width="540" alt="GLT logo">

# GLT — Go Lightweight Tools

[English](README.md) | 日本語

**ソースバージョン 1.3.1**

[ダウンロード](https://github.com/skysht3/glt/releases/latest) · [配布成果物の検証（Attestation）](#配布成果物の検証)

GLT（ぐるっと）は、開発者とAIエージェントが共通で使える、Go製の軽量な情報処理・探索ツール群です。CLIとMCPから同じ処理基盤を利用できます。

ファイルの探索、検索、読み取り、集計、構造化データの抽出・変換、文書やコードの解析を組み合わせ、一度の読み込みや走査で複数の処理を行います。AIエージェントに必要な情報だけを返せるように、出力上限、省略情報、原文の位置も扱います。

- Windows・Linux対応（amd64 / arm64）、内蔵処理は単一バイナリで動作
- CLIとstdio MCP、依存関係付きバッチ、処理結果の共有
- JSON・JSONL・YAML・TOMLの抽出・変換・構造比較、Markdownの構造解析
- CSV2枚を指定列で完全一致照合。`glt csv compare --key ID --lines left.csv right.csv` でセル値を出さずに件数と確認する行番号を取得
- コードの宣言、参照・呼び出し候補、Git差分の影響候補、Goテストログの集約
- 既定は読み取り専用。書き込みと外部実行は明示許可制
- 暗黙の外部通信、テレメトリ、常駐サービス、永続DBなし

GLTは既存の専門ツールの完全な代替を目指しません。高度な検索や構文・型解析などには、必要に応じて専用ツールを組み合わせる方針です。開発のきっかけは [fastsh](https://github.com/QwinkleTee/fastsh) です。

## 目的から探す

`glt help` で日常操作、`glt help search` でフィールドやMarkdown節のAND検索、`glt help limits` で位置とページングを確認できます。機械可読の目次は `glt --json help`、MCPでは `glt://help/start` です。分類は案内用で、権限は変わりません。従来の一覧は `glt --help` で表示できます。

1.2.0では離れた一致を別々に抜粋し、JSONLの同一レコードにある配列をまたいでAND検索できます。構文が壊れた行を飛ばして部分結果を得る場合は、結果の状態と元の行番号も確認してください。[検索例](https://skysht3.github.io/glt/visual-guide/#search-1-2)

## コマンド一覧

以下はGLTのCLIで利用できるコマンドです。内蔵処理は単一バイナリで動作し、`exec` と `session` は別途インストールされた明示許可済みのプログラムを利用します。

| 分類 | コマンド |
|---|---|
| ファイル探索・読み取り | `files`, `search`, `read`, `stat`, `wc`, `du` |
| テキスト加工 | `head`, `tail`, `nl`, `sort`, `uniq`, `cut`, `tr`, `fold`, `compact`, `outline` |
| データ・文書・コード解析 | `data`, `csv`, `md`, `code`, `impact` |
| ファイルハッシュ | `md5sum`, `sha1sum`, `sha256sum`, `sha384sum`, `sha512sum` |
| パス・実行環境 | `basename`, `dirname`, `realpath`, `pwd`, `which`, `env`, `printenv`, `hostname`, `whoami` |
| 基本ユーティリティ | `echo`, `printf`, `true`, `false`, `:`, `test`, `[`, `sleep`, `date` |
| ファイル変更（`--write`） | `mkdir`, `touch`, `cp`, `mv`, `rm`, `tee` |
| 外部プログラム（`--allow-exec`） | `exec`, `session` |
| 統合実行・CLI | `batch`, `mcp`, `version`, `help` |

CLIの別名：`cat`・`slice` → `read`、`rg`・`grep` → `search`、`fd`・`find`・`ls` → `files`。引数と動作はGLTの仕様に従い、既存コマンドとの完全互換ではありません。

各コマンドの用途・引数例・必要な権限・MCPとの対応は[コマンドリファレンス](docs/commands.md)にまとめています。`glt --help` でもCLIのヘルプを確認できます。MCPでは基本13ツールを公開し、内蔵ユーティリティは `glt_tool`、一括処理は `glt_batch` から呼び出せます。書き込み・外部実行の許可に応じて最大3ツールが追加されます。

## インストール

[Releases](https://github.com/skysht3/glt/releases/latest) からOSとCPUに合うZIPを取得します。
Intel・AMDのx64は `amd64`、ARM64は `arm64` を選びます。ARM64はクロスビルドのみ確認しています。

[配布成果物を検証](#配布成果物の検証)してからZIPを展開してください。展開した実行ファイルは直接起動するか、PATHが通った場所に置きます。

- Linux：`./glt version`
- Windows（PowerShell）：`.\glt.exe version`

## 配布成果物の検証

v1.3.1以降、4種類の配布用ZIPと `SHA256SUMS` はGitHubの署名付き証明（Attestation）の対象になっています。

- **[Immutable Releases（不変リリース）](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases)**：公開後のタグと添付ファイルの差し替えを防ぎます。GitHubがタグ・コミット・添付ファイルを関連付けるRelease Attestationを自動生成します。
- **[Artifact Attestations（成果物の証明）](https://docs.github.com/en/actions/concepts/security/artifact-attestations)**：ダウンロードしたファイルの完全性とビルドの来歴（Build Provenance）を、GLTの公開リポジトリ、リリースタグ、GitHub Actionsのワークフローを指定して検証できます。

Attestationを利用すると、利用者がバージョンごとの期待するSHA-256値を別途保管しなくても、配布成果物を検証できます。ただし、ソースコードに脆弱性や悪意のある処理が含まれていないことまで保証するものではありません。

### GitHub CLIによる検証（推奨）

最新版の [GitHub CLI](https://cli.github.com/) を用意し、必要に応じて `gh auth login` でログインしてください。
ZIPを取得したディレクトリで、展開する前に以下のコマンドを実行します。例はLinux x64です。利用する版のタグとファイル名に置き換えてください。Windowsでも、対応するZIPの名前を指定すればPowerShellから同じコマンドを利用できます。

```sh
gh release verify v1.3.1 -R skysht3/glt
gh release verify-asset v1.3.1 glt-linux-amd64.zip -R skysht3/glt
gh attestation verify glt-linux-amd64.zip --repo skysht3/glt --source-ref refs/tags/v1.3.1 --signer-workflow skysht3/glt/.github/workflows/verify.yml
```

1. `gh release verify`：リリース自体の署名付き証明を検証します。
2. `gh release verify-asset`：手元のZIPがそのリリースの添付ファイルと一致することを検証します。
3. `gh attestation verify`：指定したリポジトリ、タグ、ワークフローに基づきビルドの来歴を検証します。

3つの検証すべてが成功してから展開・実行してください。失敗した場合は展開・実行を中止してください。

### SHA-256による検証

従来のチェックサムによる検証も引き続き利用できます。v1.3.1より前の版はこちらを利用してください。同じリリースの `SHA256SUMS` を取得し、ZIPから計算した値を一覧の該当項目と照合します。

- Linux x64：`sha256sum glt-linux-amd64.zip`
- Windows x64（PowerShell）：`Get-FileHash glt-windows-amd64.zip -Algorithm SHA256`

v1.3.1以降は、上記のファイルを検証する2つのコマンドでZIPの名前を `SHA256SUMS` に置き換えると、チェックサム一覧自体も検証できます。チェックサムの照合だけを行う場合は、比較に用いる値が信頼できることが前提となります。

脆弱性の非公開報告は [SECURITY.md](SECURITY.md) を参照してください。

## ビルドして試す

Go 1.27.5以降を使用します。
初回ビルドではGoの依存モジュールを取得します。
リポジトリのルートで次のコマンドを実行します。

```sh
go build -o glt ./cmd/glt
./glt files --glob '*.go' internal
./glt search -e 'func (e *Engine) Run' -e 'func (e *Engine) walk' internal
./glt read --from 1 --to 12 internal/core/core.go
```

WindowsのPowerShellでは次のように実行できます。

```powershell
go build -o glt.exe ./cmd/glt
.\glt.exe --json search --glob '*.go' 'func ' internal
```

## 原文と対応づけて調べる

GLTは検索の前後行、設定値の抽出と変換、Markdownの節、コードの参照元、Git差分の影響候補、Goテストの失敗情報を扱えます。
以下はリポジトリのルートから実行する例です。

```sh
./glt search --before 2 --after 3 'func (g *graph) resolve' internal/core
printf '{"items":[1,2],"id":9007199254740993}\n' | ./glt data --stdin --get /id --size /items
./glt md --section ビルドして試す README.ja.md
./glt code --refs graph.resolve internal/core
```

コード解析では情報が足りない場合も候補を返します。
`--json` で `incomplete` と本文の `issues`、各関係の `basis` を確認できます。

## 複数の処理をまとめる

`glt batch` は標準入力からJSONを読み、入力順に結果を返します。
次の例は対象ファイルを一度列挙し、各ファイルを一度開いて、2種類の一致行数を別々に数えます。

```sh
./glt batch <<'JSON'
{
  "jobs": [
    {"op":"files","path":"internal/core","glob":"*.go"},
    {"op":"search","path":"internal/core","glob":"*.go","patterns":["func "],"count":true},
    {"op":"search","path":"internal/core","glob":"*.go","patterns":["type "],"count":true}
  ]
}
JSON
```

## エージェントから使う

ホストのMCP設定に実行ファイルと引数を登録します。
`--root` には、そのエージェントに読み取りを許す作業ディレクトリを指定してください。
クライアントごとの設定例や各操作の引数は[利用ガイド](docs/usage.md)にあります。

```sh
./glt mcp --root ./internal --timeout 30s --max-bytes 16384
```

## 外部ツールと組み合わせる

外部プログラムにはOS上の実行ユーザーの権限があります。
`--root` の外の読み書きや通信も可能になるため、実行を委任できる相手にだけ許可してください。

```sh
./glt --allow-exec git --timeout 10s --json exec -- git status --short
./glt --allow-exec git batch <<'JSON'
{"jobs":[
  {"op":"exec","args":["git","ls-files","--","*.go"],"id":"tracked","omit_text":true},
  {"op":"head","args":["-n","5"],"input_from":"tracked"},
  {"op":"search","patterns":["^func Test"],"regex":true,"glob":"*_test.go","count":true}
]}
JSON
```

バッチはGitが列挙したパスの先頭5件と、作業ディレクトリ内のテスト宣言に一致する行数を返します。
検索範囲には未追跡のファイルも含まれます。

## 性能

Windows amd64で長い日本語行を検索すると、1.0.3で欠けていた一致箇所を1.1.0の検索実装で取得でき、返信は65,412 Bから556 Bになりました。短い行の割り当て量は約5.8%増えています。[測定条件](docs/performance.md)

以下は **0.8.0-dev** で個別実行と統合処理を比較した結果です。今回の検索比較とは入力と条件が異なります。

| 処理 | Linux amd64 | Windows amd64 |
|---|---:|---:|
| CLI：ファイル一覧＋2種類の集計 | 10.166 → 4.032 ms（60%短縮） | 67.581 → 24.989 ms（63%短縮） |
| MCP：検索＋前後文脈の取得 | 0.372 → 0.199 ms（47%短縮） | 0.813 → 0.556 ms（32%短縮） |
| MCP：コード解析3要求（キャッシュ無効） | 4.203 → 1.326 ms（68%短縮） | 37.419 → 12.496 ms（67%短縮） |
| MCP：JSON 3項目の取得 | — | 2.524 → 0.951 ms（62%短縮） |

Windows上の合成Goテストログでは、集約結果の返信サイズが560,310 Bから289 Bになりました。これらは限定された入力と条件での測定であり、全操作や実AIモデルの入力トークン数が同じ割合で減ることを示すものではありません。

単発の大量検索ではripgrep、反復検索の一部ではfastshが優位でした。測定条件・制約・追加結果は[性能評価](docs/performance.md)を参照してください。

## 対応環境と制約

| OS / アーキテクチャ | 0.8.0-devの検証状況 |
|---|---|
| Linux amd64 | 実行・統合検証済み |
| Windows amd64 | Windows 11実機検証済み |
| Linux arm64 | クロスビルド済み（実機未検証） |
| Windows arm64 | クロスビルド済み（実機未検証） |

- Goの解析は外部パッケージを自動取得しないため、部分的な型解決になる場合があります。TypeScript、JavaScript、Rust、Pythonは字句解析による候補探索です。
- データ変換はコメントや書式を保持しません。情報の意味を安全に維持できない変換は拒否します。
- シェル構文の解釈、fastshの完全互換、専門ツールのすべての機能は提供しません。
- 内蔵操作の許可ルート制限は外部プログラムには及びません。外部実行の権限は必要な場合だけ付与してください。

配布用ZIPをローカルで作成するには、リポジトリのルートで `python3 scripts/package.py` を実行します。4ターゲットのZIPと `SHA256SUMS` が `dist/` に生成されます。

## ドキュメント

- [図で見るGLT活用ガイド](https://skysht3.github.io/glt/visual-guide/) · [ガイドのファイル](docs/visual-guide/)
- [コマンドリファレンス](docs/commands.md)
- [CLIとMCPの利用ガイド](docs/usage.md)
- [外部実行・バッチ・権限設定](docs/operations.md)
- [構造化データ、文書、コード、差分、ログの解析](docs/analysis.md)
- [性能評価と既知の制約](docs/performance.md)

## ライセンス

GLT本体および公開用の利用資料は [Apache License 2.0](LICENSE) で提供します。第三者のコード・ライセンス表示にはそれぞれの条件が適用されます。配布ZIPには `LICENSE`、`NOTICE` と `THIRD_PARTY.txt` を同梱します。
