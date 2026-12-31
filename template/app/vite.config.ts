import fs from "node:fs"
import path from "node:path"
import { fileURLToPath } from "node:url"
import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vitest/config"
import manifest from "./app.json"

const dirname = path.dirname(fileURLToPath(import.meta.url))
// 本地 dev 代理目标：默认本机平台，可用 APPDOCK_PLATFORM_URL 覆盖（conventions.md）。
const platform = process.env.APPDOCK_PLATFORM_URL ?? "http://127.0.0.1:8080"

// base 必须与发布 slug 一致（app-manifest 契约）：改 app.json 的 name 即自动跟随。
export default defineConfig({
  base: `/apps/${manifest.name}/`,
  plugins: [
    react(),
    tailwindcss(),
    {
      // 发布契约：zip 根必须含 app.json——构建时自动拷入 dist。
      name: "copy-app-json",
      apply: "build",
      closeBundle() {
        fs.copyFileSync(path.resolve(dirname, "app.json"), path.resolve(dirname, "dist/app.json"))
      },
    },
  ],
  resolve: {
    alias: { "@": path.resolve(dirname, "src") },
  },
  server: {
    port: 5174,
    proxy: {
      // 本地预览：数据面 /rest 与数据 token 换发 /api 均代理到平台（见 SKILL/conventions）
      "/rest": platform,
      "/api": platform,
    },
  },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: "./src/test/setup.ts",
  },
})
