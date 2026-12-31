# AppDock 前端开发规范（conventions）

## 技术栈（与模板一致，勿引入重型替代）

- Vite 7 + React 19 + TypeScript；Tailwind CSS 4（@tailwindcss/vite 插件）+ shadcn/ui 组件。
- 数据请求：TanStack Query；表单：react-hook-form + zod；路由：react-router-dom（如需）。
- 测试：vitest + @testing-library/react。

## 应用清单 app.json（发布契约，zip 根必须包含）

```json
{
  "name": "my-app",
  "displayName": "我的应用",
  "version": "1.0.0",
  "entry": "index.html",
  "description": "一句话描述",
  "icon": "",
  "tables": ["todos"]
}
```

- `name`：必须等于平台注册的应用 slug（`^[a-z][a-z0-9-]{1,39}$`）。
- `version`：semver；平台另维护每应用递增整数版本号。
- `entry`：相对 zip 根的入口 HTML，必须存在。
- `tables`：本应用页面用到的数据表声明，必须 ⊆ 该应用已在平台创建的表；未声明不报错但建议如实填写。
- 构建 base path：`/apps/<slug>/`（模板 vite.config.ts 读取 app.json name 自动设置）。

## 数据访问（唯一数据面：/rest）

- 基址：`<平台地址>/rest/<table>`；请求头：
  - `Authorization: Bearer <数据token>`（role=app_<slug>，1h 有效）
  - `Accept-Profile: app_<slug>`（读）；写操作另加 `Content-Profile: app_<slug>`
  - 写操作建议 `Prefer: return=representation` 拿回落库行
- 数据 token 获取：
  - **门户内（iframe）**：模板 `platform.ts` 通过 postMessage 向门户父窗口请求，token 不经 URL 传递。
  - **本地 dev**：`POST /api/apps/<slug>/token`（门户会话 JWT）换发；模板 vite 已代理 `/rest` 与 `/api` 到平台（默认 127.0.0.1:8080，可用 env 覆盖）。开发期（draft）应用即可读写。
- 过滤语法（PostgREST 水平过滤）：`?qty=gte.10&name=eq.螺丝&order=created_at.desc&limit=20&offset=0`；投影 `?select=id,name`。
- 跨应用访问被数据库 GRANT 硬隔离拒绝（401/403），不要尝试。

## 发布产物

- `npm run build` → `dist/`（模板构建脚本自动拷贝 app.json 到 dist 根）。
- 打包：`cd dist && zip -r ../dist.zip .`（zip 根直接是 index.html/app.json/assets/…，不要多套一层目录）。
- zip ≤50MB；禁止软链接与路径穿越条目（平台校验拒绝）。
- 经 MCP `create_upload` + curl PUT + `publish_app`，或门户「发布」页拖拽上传；两通道同一套校验。

## 安全与质量

- 不在前端硬编码任何长期凭据（API key 仅用于 Agent MCP 配置）。
- 表单输入用 zod 校验；错误提示用后端 message（可操作）。
- 提交前跑 `npm run check`（tsc + vitest + build）。
