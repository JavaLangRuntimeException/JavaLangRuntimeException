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

taramanji cloud の公開バケット `blog`（https://cloud.taramanji.com のストレージ）の `<スラッグ>/` に置き、記事には `![説明](images/01.png)` と書く。
`https://blog-storage-cloud.taramanji.com/<スラッグ>/01.png` になる。バケットの中身はログインなしで誰でも見られるので、公開してよい画像だけを置く。

## 確かめる・出す

- `npm run dev` → http://blogs.localhost:5173
- PR → main（stg）→ タグ `v*`（本番）。ほかの画面と同じ流れ
