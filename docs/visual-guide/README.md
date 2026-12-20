# GLT — ビジュアル活用ガイド / Visual use-case guide

GLTの操作を、入力・図解・コマンド・実行結果・用途の順に紹介するガイドです。速度や圧縮率だけでは伝わりにくい、データの変換・照合、文書の構造、コードの関連性、実行結果の整理を取り上げています。

A visual, example-driven guide to GLT: inputs, diagrams, commands, actual output and practical applications.

| 言語 / Language | Web | HTML | 図 / Figures |
|---|---|---|---|
| 日本語 | [活用ガイド](https://skysht3.github.io/glt/visual-guide/) | [index.html](index.html) | [images/ja/](images/ja/) |
| English | [Use-case guide](https://skysht3.github.io/glt/visual-guide/index.en.html) | [index.en.html](index.en.html) | [images/en/](images/en/) |

ローカルで閲覧する場合はHTMLと `images/` を同じディレクトリ構成で保存してブラウザで開いてください。外部ライブラリ・サーバーは不要です。各HTMLには再現用サンプル一式（ZIP）と、実際のコマンド・出力を収録しています。図はSVGと1200×675のPNGを言語ごとに個別ファイルで格納しています。

For offline viewing, keep the HTML files and the `images/` directory in the same layout. No external libraries or server are needed. Each HTML guide includes reproducible sample files (ZIP), commands and recorded outputs. The figures are stored individually as SVGs and 1200×675 PNGs.

## 内容 / Topics

- 検索と再取得：長い行、フィールド・節のAND検索、複数ログの一括取得、Windows測定結果 / Search, retrieval and Windows measurements
- 構造化データ：設定差分、必要な配列の抽出、値・配列サイズの確認、変換時の値保持と拒否、構造ハッシュ、JSONL
- Markdown：見出し・セクション、ブロック、リンク検証
- コード：シンボル・関数本体、参照・呼び出し、経路のグラフ、Rustの候補検出、変更影響
- 実行・バッチ：Goテストイベント、中間結果の受け渡し、同じ入力から複数の検査

実行例はWindows amd64のGLT v1.1.0で検証済みです。図は読みやすいように入力・出力を抜粋しており、詳細欄では実際の出力を確認できます。

The examples were run using GLT v1.1.0 (Windows amd64). Diagrams illustrate selected parts of the input and output; expand each example to read the actual recorded results.

[v1.2.0の検索](https://skysht3.github.io/glt/visual-guide/#search-1-2) · [Search in v1.2.0](https://skysht3.github.io/glt/visual-guide/index.en.html#search-1-2)
