# 技術ブログの記事

`<スラッグ>.md` を 1 つ置くと、https://blogs.taramanji.com/<スラッグ> に出る（ファイル名は英小文字・数字・ハイフン）。

```markdown
---
title: 記事の題名
date: 2026-12-30
description: 一覧と、共有されたときに出る 1〜2 文
tags: kubernetes, namespace
draft: true
---

本文。見出しは ## から。
```

- 書き方は Qiita と同じ（表・```` ```yaml:ファイル名 ````・`:::note info` / `warn` / `alert`）。生の HTML は使えない
- `updated: 2027-01-10`（更新日）と `image: images/cover.png`（共有の画像。なければ記事の最初の画像）も書ける
- `draft: true` の間は開発サーバーでだけ見える。ただしこのリポジトリは公開なので、push すると下書きも GitHub では読める

## 画像

開発サーバーで記事を開き、画像を**入れたい場所にドラッグ&ドロップ**する（青い線の位置に入る。何枚でもまとめて置ける）。

- taramanji cloud の公開バケット `blog` の `<スラッグ>/` にアップロードし、Markdown のその行に `![元の名前](images/<名前>-<ハッシュ>.png)` を書き足す。説明（`[]` の中）は、あとで読む人に伝わる言葉に直す
- 使えるのは png・jpg・gif・webp、1 枚 20 MB まで
- 落とした瞬間に、誰でも見られる場所に置かれる。公開してよい画像だけにする
- 記事から行を消しても、バケットの画像は残る。消すときはコンソールのストレージから

はじめに 1 回だけ（ログインが切れたら 2 行目をもう一度）:

```sh
brew install cloudflared
cloudflared access login https://cloud.taramanji.com
```

コンソールのストレージから `<スラッグ>/` に自分で置いて、`![説明](images/01.png)` と書いてもよい（`https://blog-storage-cloud.taramanji.com/<スラッグ>/01.png` になる）。

## 確かめる・出す

- `npm run dev` → http://blogs.localhost:5173（Markdown を保存すると、読んでいる位置のまま本文が変わる）
- PR → main（stg）→ タグ `v*`（本番）。ほかの画面と同じ流れ
