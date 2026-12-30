import path from "node:path"
import { fileURLToPath } from "node:url"
import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vitest/config"
import manifest from "./app.json"

const dirname = path.dirname(fileURLToPath(import.meta.url))

// base 必须与发布 slug 一致（app-manifest 契约）：改 app.json 的 name 即自动跟随。
export default defineConfig({
  base: `/apps/${manifest.name}/`,
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { "@": path.resolve(dirname, "src") },
  },
  server: {
    port: 5174,
    proxy: {
      // 本地预览：数据接口代理到平台（开发 token 由开发者手工注入，见 SKILL）
      "/rest": "http://127.0.0.1:8080",
    },
  },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: "./src/test/setup.ts",
  },
})
