# GLT — ビジュアル活用ガイド / Visual use-case guide

GLTの操作を、入力・図解・コマンド・実行結果・用途の順に紹介するガイドです。速度や圧縮率だけでは伝わりにくい、データの変換・照合、文書の構造、コードの関連性、実行結果の整理を取り上げています。

A visual, example-driven guide to GLT: inputs, diagrams, commands, actual output and practical applications.

| 言語 / Language | Web | HTML | 図 / Figures |
|---|---|---|---|
| 日本語 | [活用ガイド](https://skysht3.github.io/glt/visual-guide/) | [index.html](index.html) | [images/ja/](images/ja/) |
| English | [Use-case guide](https://skysht3.github.io/glt/visual-guide/index.en.html) | [index.en.html](index.en.html) | [images/en/](images/en/) |

ローカルで閲覧する場合はHTMLと `images/` を同じディレクトリ構成で保存してブラウザで開いてください。外部ライブラリ・サーバーは不要です。各HTMLには再現用サンプル一式（ZIP）と、実際のコマンド・出力を収録しています。図はSVGと1200×675のPNGを言語ごとに個別ファイルで格納しています。

For offline viewing, keep the HTML files and the `images/` directory in the same layout. No external libraries or server are needed. Each HTML guide includes reproducible sample files (ZIP), commands and recorded outputs. The figures are stored individually as SVGs and 1200×675 PNGs.

## 用途別の目次 / Browse by task

日英とも6分類・25例。各リンクから該当する例に移動できます。

| 分類 | 日本語 | English |
|---|---|---|
| 検索と再取得 | [離れた一致と訂正](index.html#search-1-2)・[配列内のAND検索](index.html#each-hit)・[不正行と部分結果](index.html#skip-invalid) | [Distant matches](index.en.html#search-1-2) · [Array elements](index.en.html#each-hit) · [Skipped records](index.en.html#skip-invalid) |
| 構造化データ | [設定差分](index.html#compare)・[CSV照合](index.html#csv-1-3) | [Configuration changes](index.en.html#compare) · [CSV comparison](index.en.html#csv-1-3) |
| 文書の解析 | [Markdownの章](index.html#sections) | [Markdown sections](index.en.html#sections) |
| コードの探索 | [シンボル](index.html#symbols) | [Symbols](index.en.html#symbols) |
| 変更とテスト | [変更影響](index.html#impact) | [Change impact](index.en.html#impact) |
| 処理の組み合わせ | [中間結果の受け渡し](index.html#pipeline) | [Pipelines](index.en.html#pipeline) |

Linux amd64で検索の追加3例をv1.3.0候補、CSV照合をv1.3.2候補で、従来の21例はWindows amd64のv1.1.0で実行しました。図は要点を抜粋しています。各例の詳細欄で入力と実際の出力を確認できます。

On Linux amd64, we tested the three additional search examples with the v1.3.0 candidate and the CSV comparison with the v1.3.2 candidate. The original 21 examples ran on Windows amd64 with v1.1.0. Expand any example to see its inputs and recorded output.
