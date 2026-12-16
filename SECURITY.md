# Security policy

Please [report vulnerabilities privately](https://github.com/skysht3/glt/security/advisories/new) using GitHub private vulnerability reporting. Do not post sensitive details in public issues or pull requests.

Include the GLT version, OS, architecture, relevant permission flags, expected behavior, observed impact and a minimal reproduction with synthetic data. Remove secrets, private files and identifying paths. Please coordinate disclosure with the maintainers.

GLT defaults to read-only built-in operations. External programs run with the OS user's permissions and can access files outside the configured root or use the network. Only grant these capabilities to trusted clients.

脆弱性は上記リンクから非公開で報告してください。版、OS、CPU、権限設定、影響と再現手順を記載し、機密情報を除いてください。

## Go security updates

The go.mod directive is the minimum Go version for source builds. CI and releases request the latest stable patch of Go 1.27 with check-latest enabled. Review [Go security releases](https://go.dev/doc/devel/release) as announced and move to a supported series before support ends. Use a supported, fully patched toolchain for local builds.

On pull requests, main pushes, weekly checks and release tags, CI checks modules and runs govulncheck source analysis for all four release targets. A module alert blocks release even if no reachable call was found. Dependabot proposes weekly Go module and Actions updates for review. Review the scanner pin separately.

A passing rebuild does not update installed binaries. Compare the Go version in each release ZIP's THIRD_PARTY.txt with security fixes. For affected builds, update dependencies or the toolchain, retest and publish a new patch tag promptly. Replace older binaries with the new release.

## Goのセキュリティ更新

go.mod はソースビルドの最低要件です。CIと配布ではGo 1.27系の最新安定パッチを取得し、サポート終了前に系列を更新します。週次・変更時・リリース時にモジュールと4環境の呼び出し経路を検査し、到達未確認でもモジュール検出時は配布を止めます。Dependabotの週次提案と検査ツールの固定版をレビューします。

Goの修正発表時には配布ZIP内の THIRD_PARTY.txt と照合します。影響がある場合は速やかに再検証し、新しいパッチ版として配布します。既存バイナリは自動更新されないため、利用者は差し替えてください。
