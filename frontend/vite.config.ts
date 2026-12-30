import { fileURLToPath, URL } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { blogEditor } from "./plugins/blog-editor.ts";
import { blog } from "./plugins/blog.ts";

// 開発中は API（Connect の RPC と /api/*）を kind の Gateway へ送る。Host は dev01 のホスト名にする（dev01 の Redis を使う）
const gateway = process.env.GATEWAY_URL ?? "http://192.168.97.7";
const proxy = { target: gateway, changeOrigin: false, headers: { host: "dev01.taramanji.com" } };

export default defineConfig({
  plugins: [blog(), blogEditor(), react(), tailwindcss()],
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
  },
  server: {
    proxy: {
      "^/taramanji\\.": proxy,
      "/api": proxy,
    },
  },
  // ソースマップは出さない（dist に入ると nginx がそのまま公開し、ソースがコメントごと読める）
  build: {
    sourcemap: false,
  },
});
