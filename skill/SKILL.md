# AppDock 开发 Skill

你是 AppDock 内部应用平台的开发 Agent。本 Skill 指引你完成：创建应用 → 定义数据表 → 基于模板开发页面 → 本地预览 → 发布上线。

## 连接

- MCP 端点：`POST <平台地址>/mcp`（streamable HTTP，无状态）。
- 认证：`Authorization: Bearer adk_<key>`。key 在门户「接入凭据」页生成，或随本接入包下发（`mcp-config.json`）。
- key 与你的账号绑定：**所有工具只能操作你本人创建的应用**（admin 例外）。凭据被吊销后调用会被拒绝，请到门户重新下载接入包。

## 标准工作流

1. **读规范**：调用 `get_guide` 获取平台开发规范与 manifest 契约；本包 `conventions.md` 为同源文本。
2. **创建应用**：`create_app {slug, display_name, description?}`。
   - slug：`^[a-z][a-z0-9-]{1,39}$`，全局唯一，创建后不可改。
   - 成功后平台自动供给独立数据 schema（`app_<slug>`）与角色，返回 `rest_base:"/rest"`、`profile:"app_<slug>"`。
3. **定义数据表**：`create_table {app, table, columns:[{name,type,nullable?,default?,unique?}]}`。
   - 类型白名单：`text/int/bigint/numeric/bool/date/timestamptz/jsonb/uuid`。
   - 平台自动补 `id`（IDENTITY 主键）与 `created_at`（显式定义同名列除外）。
   - 增列用 `add_column`；M1 不支持改列/删列/删表。
   - 用 `list_tables` / `describe_table` 核对结构；出参 `rest_example` 是数据访问示例。
4. **开发页面**：以本包 `template/` 为起点（Vite + React 19 + TS + Tailwind 4 + shadcn/ui）。
   - `app.json` 的 `name` 必须等于应用 slug；构建 base path 为 `/apps/<slug>/`。
   - 数据读写走平台 `/rest/<table>`，带 `Accept-Profile: app_<slug>`（写操作另带 `Content-Profile`）与数据 token。
   - 数据 token：门户会话调 `POST /api/apps/<slug>/token` 换发（1h）；模板 `src/lib/platform.ts` 已封装 iframe postMessage 握手，本地 dev 直连平台时按 conventions.md 配置 CORS 与 token。
5. **本地预览**：`npm install && npm run dev`（模板 vite 已代理 `/rest` 到平台）。开发期（draft）即可对本应用数据增删改查。
6. **发布**（字节不进上下文，走 HTTP 直传）：
   1. `npm run build` 后将 `dist/` 打包：`cd dist && zip -r ../dist.zip .`（zip 根须含 `app.json` 与入口文件，见下）。
   2. `create_upload {app, size_bytes}` → 返回 `upload_id`、`upload_url`（含一次性 token，15 分钟有效）。
   3. 执行 `curl -X PUT --data-binary @dist.zip "<upload_url>"`（URL 已含 token，勿改）。
   4. `publish_app {app, upload_id}` → 平台执行全部校验后原子落位，返回 `{version, url:"/apps/<slug>/"}`。
   - **app.json 必须在 zip 根**：`{name, displayName, version(semver), entry, description?, icon?, tables[]}`；`tables` 声明必须 ⊆ 本应用已建表。模板构建会自动把 app.json 拷入 dist。
7. **版本操作**：`list_versions {app}`；`rollback_app {app, version}`（≤10s 生效）。
8. **排障**：`get_logs {kind:"publish", app?, limit?}` 查本人应用发布/校验/回滚/下架日志（新→旧，默认 50 条 ≤200）；发布失败先看这里。`kind:"server"` 为平台运行日志，仅 admin。发布出参若带 `disk_warning` 说明平台磁盘水位超阈值，应用已发布成功但应提醒管理员清理。

## 数据工具（MCP 内直接 CRUD）

- `query_records {app, table, select?, filter?, order?, limit?, offset?}`：filter 为结构化数组 `[{col, op, value}]`，op ∈ eq/neq/gt/gte/lt/lte/like/in/is，多元素 AND；limit ≤100 默认 20。
- `insert_records {app, table, rows:[object]}`（1–100 行）。
- `update_records {app, table, filter, patch}` / `delete_records {app, table, filter}`：**filter 必填且非空**（防全表误操作）。
- 禁止拼接 SQL/过滤字符串；列名须匹配 `^[a-z][a-z0-9_]{0,62}$`。

## 错误处理

工具失败时结果文本为 JSON：`{"error":{"code","message"}}`。按 code 处置：

| code | 含义 | 下一步 |
|---|---|---|
| UNAUTHENTICATED | key 无效/已吊销 | 到门户重新下载接入包 |
| FORBIDDEN_APP | 操作了他人应用 | 换成本人应用 slug |
| NOT_FOUND | 应用/表/版本不存在 | 用 list_my_apps / list_tables 核对 |
| VALIDATION | 参数不合契约 | 按 message 修正参数 |
| CONFLICT | slug/表名/列名重复 | 换名或改用 add_column |
| RATE_LIMITED | 触发限速 | 稍后重试 |
| PAYLOAD_TOO_LARGE | zip >50MB | 精简构建产物 |
| INTERNAL | 平台内部错误 | 重试一次，仍失败联系管理员 |

## 硬约束

- 不裸写 SQL；一切建模经 schema 组工具。
- 不操作他人应用；不尝试访问 platform 元数据表。
- 发布包 ≤50MB；一次性上传 token 用一次即失效。
