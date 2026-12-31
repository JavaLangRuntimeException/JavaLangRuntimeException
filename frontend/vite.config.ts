import { fileURLToPath, URL } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { blog } from "./plugins/blog-shell.ts";

// 開発中は API（Connect の RPC と /api/*）を kind の Gateway へ送る。Host は dev01 のホスト名にする（dev01 の Redis を使う）
const gateway = process.env.GATEWAY_URL ?? "http://192.168.97.7";
const proxy = { target: gateway, changeOrigin: false, headers: { host: "dev01.taramanji.com" } };

export default defineConfig({
  plugins: [blog(), react(), tailwindcss()],
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
  },
  server: {
    proxy: {
      "^/taramanji\\.": proxy,
      // 技術ブログの管理画面の読み書き。ブログのホストにだけある
      "/api/blog": { ...proxy, headers: { host: "dev01-blogs.taramanji.com" } },
      "/api": proxy,
      // 技術ブログの記事（本番の公開バケット）。別の置き場所で試すときは BLOG_BUCKET_URL
      "/_data": { target: process.env.BLOG_BUCKET_URL ?? "https://blog-storage-cloud.taramanji.com", changeOrigin: true, rewrite: (path) => path.replace("/_data/", "/posts/") },
    },
  },
  // ソースマップは出さない（dist に入ると nginx がそのまま公開し、ソースがコメントごと読める）
  build: {
    sourcemap: false,
  },
});
