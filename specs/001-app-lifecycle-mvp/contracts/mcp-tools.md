# Contract: MCP 工具面（16 工具 / 5 组）

## 传输与认证
- 端点：`POST /mcp`，streamable HTTP，无状态（go-sdk v1.7+，兼容 2026-07-28 与 2025 系规范，以 T009 真机协商为准）。
- 认证：`Authorization: Bearer adk_<key>`（门户生成，SHA-256 入库，可吊销）。key 映射用户身份；**所有工具只能操作该用户拥有的应用**（admin 可操作全部）。
- 错误：JSON-RPC error，`data.code` 取平台码：`UNAUTHENTICATED / FORBIDDEN_APP / NOT_FOUND / VALIDATION / CONFLICT / RATE_LIMITED / PAYLOAD_TOO_LARGE / INTERNAL`，`message` 必须可操作（告诉 Agent 下一步怎么改）。
- 所有写操作落审计（FR-011）。工具输出紧凑 JSON，默认小分页。

## docs 组
### get_guide
入参：无。出参：`{guide_md, conventions_md, manifest_spec, workflow[]}`（Skill 同源文本，含上传 curl 示例与 base path 约定）。

## app 组
### create_app
入参：`{slug* (^[a-z][a-z0-9-]{1,39}$), display_name* (1–40), description? (≤200)}`
出参：`{slug, display_name, status:"draft", rest_base:"/rest", profile:"app_<slug>"}`；错误：CONFLICT（重名）、VALIDATION。副作用：建 schema+角色（plan D3）。
### list_my_apps
入参：无。出参：`{apps:[{slug, display_name, status, current_version, tables_count}]}`

## schema 组（声明式，禁止裸 SQL；类型白名单：text/int/bigint/numeric/bool/date/timestamptz/jsonb/uuid）
### create_table
入参：`{app*, table* (^[a-z][a-z0-9_]{0,62}$), columns*:[{name*, type*(白名单), nullable?=false, default?, unique?=false}] (1–30 列)}`
行为：自动补 `id BIGINT IDENTITY PRIMARY KEY` 与 `created_at TIMESTAMPTZ DEFAULT now()`（除非显式定义同名列）；表名/列名严格正则校验防注入。
出参：`{table, columns[], rest_example}`；错误：CONFLICT、VALIDATION。
### add_column
入参：`{app*, table*, column*:{name,type,nullable?=true,default?}}`。M1 不支持改列/删列/删表（VALIDATION 明示）。
### list_tables
入参：`{app*}` → `{tables:[{name, columns_count}]}`
### describe_table
入参：`{app*, table*}` → `{columns[], rest_example}`（含过滤/分页示例）

## data 组（内部经 PostgREST 通道，与前端同路径；filter 为结构化数组，禁止字符串拼接）
filter 元素：`{col, op: eq|neq|gt|gte|lt|lte|like|in|is, value}`；多元素 AND。
### query_records
入参：`{app*, table*, select?[], filter?[], order?:"col.asc|desc", limit?=20 (≤100), offset?=0}` → `{rows[], returned}`
### insert_records
入参：`{app*, table*, rows*:[object] (1–100)}` → `{inserted[], count}`
### update_records
入参：`{app*, table*, filter* (非空), patch*:{col:val}}` → `{affected}`；空 filter → VALIDATION。
### delete_records
入参：`{app*, table*, filter* (非空)}` → `{affected}`；空 filter → VALIDATION。

## publish 组（字节不过 LLM 上下文，plan D5）
### create_upload
入参：`{app*, size_bytes* (≤52428800)}` → `{upload_id, upload_url, expires_at(15min), curl_example}`
说明：Agent 随后执行 `curl -X PUT --data-binary @dist.zip "<upload_url>?token=..."`（一次性 token）。
### publish_app
入参：`{app*, upload_id*}` → `{version, semver, url:"/apps/<slug>/", published_at}`
行为：执行 app-manifest.md 全部校验 → 原子落位 → 软链切换 → NOTIFY；错误：VALIDATION（逐条原因）、NOT_FOUND（upload 过期/已用）。
### list_versions
入参：`{app*}` → `{versions:[{version, semver, channel, created_at, is_current}]}`
### rollback_app
入参：`{app*, version*}` → `{current_version}`；错误：NOT_FOUND（版本已被 GC）。

## debug 组
### get_logs
入参：`{app?, kind*: publish|server, limit?=50 (≤200)}` → `{entries:[{ts, level, event, detail}]}`
权限：publish=本人应用发布/校验日志；server=仅 admin。

## 覆盖对照
FR-004 → 全部 16 工具；FR-005 → create_app；FR-006 → schema 组；FR-007 → data 组；FR-008/009 → publish 组；FR-011 → 写操作审计。
