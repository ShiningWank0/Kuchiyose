# kuchiyose

持っている本をバーコードで登録し、書店でその本を持っているかをすぐ確かめるための、1 人用の蔵書アプリです。

## できること

- バーコードを読むだけで本を登録する(日本の本と欧米の本。ISBN のない本は手入力)。
- 書店で「確認だけ」のモードで読み、持っているか・別の版を持っているか・前に持っていたかをすぐ出す。
- 表紙を撮ると、四隅を自動で見つけて切り取る(ずれていれば手で直す)。
- シリーズの抜けた巻、新刊の一覧、買う予定の本、タグ、置き場所のメモ、CSV の書き出し・取り込み。
- Android のアプリは、オフラインでも登録と確認ができ、つながったときに送る。

## 構成

```mermaid
flowchart LR
  B[ブラウザー<br>素の JavaScript] -->|HTTPS| P[前段の認証プロキシ<br>forward-auth 型]
  A[Android アプリ<br>Kotlin] -->|HTTPS| P
  P --> K[kuchiyose サーバー<br>Go・コンテナ]
  K --- D[(SQLite と表紙の画像<br>ボリューム)]
  K -->|本の情報の問い合わせ| S[外の情報源<br>NDL・openBD・Open Library]
```

- サーバー: Go の 1 つのバイナリ。Web の画面もここから返す。
- ログイン: kuchiyose はパスワードを持たず、前段の認証プロキシ(Pangolin、Authelia、oauth2-proxy など)のログインを使う。
- Android アプリ: Android 15 以上。Web の画面を包まず、軽いネイティブアプリとして作る。

## コンテナを作る

```sh
docker build --build-arg RELEASE_REPO=<持ち主>/<リポジトリ> --tag kuchiyose .
```

Web の外の部品は、ビルドのときに取ってきて SHA-256 を確かめます。このリポジトリの CI で作った部品(OpenCV.js)は GitHub のリリースに置いてあり、`RELEASE_REPO` にそのリリースのあるリポジトリを渡す必要があります。

## 文書

| 文書 | 中身 |
|---|---|
| [DESIGN.md](DESIGN.md) | 見た目の決まり(色・文字・部品・配置) |
| [AGENTS.md](AGENTS.md) | このリポジトリで作業するときの決まり(供給元の固定・版の上げ方など) |

## ライセンス

[MIT](LICENSE)
