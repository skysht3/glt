<img src="logo.png" width="540" alt="GLT logo">

# GLT — Go Lightweight Tools

English | [日本語](README.ja.md)

**Source version 1.3.1**

[Download](https://github.com/skysht3/glt/releases/latest) · [Release verification (Attestation)](#release-verification)

GLT is a lightweight, general-purpose information processing and exploration toolkit written in Go for developers and AI agents alike. Its CLI and MCP server share the same execution engine.

GLT combines file discovery, search, reading, aggregation, structured data extraction and conversion, and document and code analysis. It shares file reads and traversal across operations to avoid unnecessary work, and returns only the required information with source locations, output limits, and explicit truncation metadata.

- Cross-platform: Windows and Linux (amd64 and arm64); built-in operations run in a single binary.
- CLI and stdio MCP, dependency-aware batching, and shared processing results.
- JSON, JSONL, YAML, and TOML extraction, conversion, and structural comparison; Markdown structure analysis.
- Compare two CSVs by exact key without printing cell values. `glt csv compare --key ID --lines left.csv right.csv` reports counts and record start lines.
- Code declarations, reference and call candidates, Git diff impact candidates, and Go test event aggregation.
- Read-only by default; writes and external commands require explicit permission.
- No implicit network communication, telemetry, background service, or persistent database.

GLT is not intended to replace every specialized tool. Use dedicated tools when advanced search or deeper language analysis is needed. The project was inspired by [fastsh](https://github.com/QwinkleTee/fastsh).

## Start with a task

Run `glt help` for everyday commands, `glt help search` to combine terms in a field or Markdown section, and `glt help limits` for byte ranges and paging. Use `glt --json help` for the topic list or read the MCP resource `glt://help/start`. These levels only organize guidance. Use `glt --help` for the existing command list.

Version 1.2.0 adds separate excerpts for distant matches, AND search across selected strings in a JSONL array, and optional partial results from JSONL with malformed records. When records are skipped, check the result status and the source line numbers before using the matches. [Search examples](https://skysht3.github.io/glt/visual-guide/index.en.html#search-1-2).

## Command overview

GLT includes the following CLI commands. They are built into GLT; `exec` and `session` integrate separately installed, explicitly allowed programs.

| Category | Commands |
|---|---|
| File discovery and reading | `files`, `search`, `read`, `stat`, `wc`, `du` |
| Text processing | `head`, `tail`, `nl`, `sort`, `uniq`, `cut`, `tr`, `fold`, `compact`, `outline` |
| Structured data and analysis | `data`, `csv`, `md`, `code`, `impact` |
| File hashes | `md5sum`, `sha1sum`, `sha256sum`, `sha384sum`, `sha512sum` |
| Paths and environment | `basename`, `dirname`, `realpath`, `pwd`, `which`, `env`, `printenv`, `hostname`, `whoami` |
| Basic utilities | `echo`, `printf`, `true`, `false`, `:`, `test`, `[`, `sleep`, `date` |
| File changes (`--write`) | `mkdir`, `touch`, `cp`, `mv`, `rm`, `tee` |
| External programs (`--allow-exec`) | `exec`, `session` |
| Orchestration and CLI | `batch`, `mcp`, `version`, `help` |

CLI aliases: `cat` and `slice` → `read`; `rg` and `grep` → `search`; `fd`, `find` and `ls` → `files`. These aliases use GLT's own arguments and semantics, not full compatibility with the original utilities.

The [command reference](docs/commands.md) lists the purpose, example arguments, required permissions and MCP mapping for each command. Run `glt --help` for the built-in CLI help. MCP exposes 13 tools by default, including `glt_tool` for local utilities and `glt_batch` for batching; writes and external execution add up to three more tools when enabled.

## Install

Download the ZIP for your OS and CPU from [Releases](https://github.com/skysht3/glt/releases/latest). Choose `amd64` for Intel/AMD x64 or `arm64` for ARM64. The ARM64 builds have only been cross-compiled.

[Verify the downloaded ZIP](#release-verification) before extracting it. Place the executable in a directory on your PATH or run it directly.

- Linux: `./glt version`
- Windows (PowerShell): `.\glt.exe version`

## Release verification

Starting with v1.3.1, all four portable ZIPs and `SHA256SUMS` are covered by GitHub's signed attestations.

- **[Immutable Releases](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases):** the published tag and attached files cannot be replaced. GitHub automatically creates a Release Attestation linking the tag, commit and assets.
- **[Artifact Attestations](https://docs.github.com/en/actions/concepts/security/artifact-attestations) (Build Provenance):** verify the integrity and build provenance of the downloaded file against GLT's public repository, release tag and GitHub Actions workflow.

Attestation verification lets you verify a download without independently storing an expected SHA-256 value for each version. It does not establish that the source code is free of vulnerabilities or malicious behavior.

### Verify with GitHub CLI (recommended)

Install or update [GitHub CLI](https://cli.github.com/) and sign in with `gh auth login` if needed. Run the following commands from the directory containing the downloaded ZIP before extracting it. The example uses Linux x64; replace the tag and file name with the ones you downloaded. The same commands work in Windows PowerShell with the corresponding Windows ZIP.

```sh
gh release verify v1.3.1 -R skysht3/glt
gh release verify-asset v1.3.1 glt-linux-amd64.zip -R skysht3/glt
gh attestation verify glt-linux-amd64.zip --repo skysht3/glt --source-ref refs/tags/v1.3.1 --signer-workflow skysht3/glt/.github/workflows/verify.yml
```

1. `gh release verify`: verifies the signed release record.
2. `gh release verify-asset`: checks that your local ZIP matches an asset in that release.
3. `gh attestation verify`: verifies build provenance for the specified repository, tag and workflow.

Proceed only if all three commands succeed. If verification fails, do not extract or run the file.

### Verify with SHA-256

The conventional checksum method remains available, including for releases before v1.3.1. Download `SHA256SUMS` for the same release and compare the ZIP's calculated hash with its entry.

- Linux x64: `sha256sum glt-linux-amd64.zip`
- Windows x64 (PowerShell): `Get-FileHash glt-windows-amd64.zip -Algorithm SHA256`

For v1.3.1 and later, you can also verify the checksum list itself by replacing the ZIP file name with `SHA256SUMS` in the two file verification commands above. A checksum comparison alone depends on the authenticity of the expected hash.

See the [security policy](SECURITY.md) for private reporting.

## Build and try

Go 1.27.5 or later is required. The first build downloads the Go module dependencies.
Run the following from the repository root:

```sh
go build -o glt ./cmd/glt
./glt files --glob '*.go' internal
./glt search -e 'func (e *Engine) Run' -e 'func (e *Engine) walk' internal
./glt read --from 1 --to 12 internal/core/core.go
```

On Windows with PowerShell:

```powershell
go build -o glt.exe ./cmd/glt
.\glt.exe --json search --glob '*.go' 'func ' internal
```

## Explore information with source locations

GLT can retrieve surrounding lines, extract and convert configuration values, read Markdown sections, identify code references and candidates affected by Git diffs, and summarize Go test failures.
Run these examples from the repository root:

```sh
./glt search --before 2 --after 3 'func (g *graph) resolve' internal/core
printf '{"items":[1,2],"id":9007199254740993}\n' | ./glt data --stdin --get /id --size /items
./glt md --section build-and-try README.md
./glt code --refs graph.resolve internal/core
```

Code analysis may return candidates when there is insufficient information to resolve a relationship. Use `--json` to inspect `incomplete`, `issues`, and each relationship’s `basis`.

## Batch multiple operations

`glt batch` reads JSON from standard input and returns results in input order.
The following example enumerates files once, opens each file once, and separately counts matches for two patterns:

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

## Use with AI agents

Register the executable and its arguments in your MCP host configuration. Set `--root` to the working directory that the agent is allowed to read.
See the [usage guide (Japanese)](docs/usage.md) for client configuration examples and operation arguments.

```sh
./glt mcp --root ./internal --timeout 30s --max-bytes 16384
```

## Combine with external tools

External programs run with the OS privileges of the user running GLT. They can access files outside `--root` and use the network. Allow execution only for trusted callers and programs.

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

The batch returns the first five paths listed by Git and the number of matching test declaration lines in the working directory. The search may include untracked files.

## Performance

In a Windows amd64 test with a long Japanese line, the 1.1.0 search implementation returned the missing match in 556 B compared with 65,412 B for 1.0.3. Short-line searches allocated 5.8% more bytes per operation. See the [measurement conditions](docs/performance.md).

These measurements compare separate and shared operations on **0.8.0-dev**. These older tests used different inputs.

| Workload | Linux amd64 | Windows amd64 |
|---|---:|---:|
| CLI: list files and count two patterns | 10.166 → 4.032 ms (60% less time) | 67.581 → 24.989 ms (63% less time) |
| MCP: search and retrieve context | 0.372 → 0.199 ms (47% less time) | 0.813 → 0.556 ms (32% less time) |
| MCP: three code-analysis requests (cache off) | 4.203 → 1.326 ms (68% less time) | 37.419 → 12.496 ms (67% less time) |
| MCP: retrieve three JSON values | — | 2.524 → 0.951 ms (62% less time) |

In a synthetic Go test log workload on Windows, aggregation reduced the MCP response from 560,310 B to 289 B. These figures apply to specific inputs and test conditions; they do not imply equivalent reductions for all operations or actual model input tokens.

Ripgrep was faster for a large one-off search, and fastsh performed better in some repeated-search workloads. See the [performance report (Japanese)](docs/performance.md) for measurement conditions, limitations, and additional results.

## Supported platforms and limitations

| OS / architecture | Validation status (0.8.0-dev) |
|---|---|
| Linux amd64 | Runtime and integration tests passed |
| Windows amd64 | Tested on a physical Windows 11 system |
| Linux arm64 | Cross-built; not runtime-tested on ARM64 |
| Windows arm64 | Cross-built; not runtime-tested on ARM64 |

- Go analysis does not automatically download external packages and may therefore have partial type resolution. TypeScript, JavaScript, Rust, and Python use lexical analysis to find candidates.
- Data conversion does not preserve comments or layout. Conversions that cannot safely retain the meaning of the data are rejected.
- GLT does not implement general shell syntax, full fastsh compatibility, or all features of specialized tools.
- The allowed-root restriction on built-in operations does not apply to external programs. Grant execution permission only when needed.

To create portable ZIP archives locally, run `python3 scripts/package.py` from the repository root. Archives for the four targets and `SHA256SUMS` are written to `dist/`.

## Documentation

- [Visual use-case guide (English)](https://skysht3.github.io/glt/visual-guide/index.en.html) · [Guide files](docs/visual-guide/)

The other detailed guides are currently written in Japanese.

- [Command reference](docs/commands.md)
- [CLI and MCP usage](docs/usage.md)
- [External commands, batching, and permissions](docs/operations.md)
- [Structured data, documents, code, diffs, and log analysis](docs/analysis.md)
- [Performance and known limitations](docs/performance.md)

## License

GLT and its public user documentation are provided under the [Apache License 2.0](LICENSE). Third-party components and notices remain subject to their respective terms. Portable ZIP archives include `LICENSE`, `NOTICE`, and `THIRD_PARTY.txt`.
