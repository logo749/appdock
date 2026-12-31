# Implementation Plan: AppDock MVP —— 应用开发到发布的完整闭环

**Feature**: `001-app-lifecycle-mvp` | **Date**: 2026-12-30 | **Spec**: [spec.md](./spec.md)（已确认）

## Summary

按 spec 实现"OpenCode + Skill 开发 → MCP/网页双通道发布 → 门户展示使用"的完整闭环。技术方案：单台 Linux 原生进程部署（无容器），Go 单二进制承载门户/管理面/MCP/静态托管/数据代理，PostgreSQL + PostgREST 提供数据面，前端统一 React + Vite + TypeScript + Tailwind + shadcn/ui。

## Technical Context

**Language/Version**: Go ≥1.24（平台核心）；TypeScript 5.x / React 19 / Vite 7（前端）
**Primary Dependencies**:
- Go：`github.com/modelcontextprotocol/go-sdk` v1.7+（官方 Tier 1，兼容 2026-07-28 与 2025 系规范）、`jackc/pgx/v5`、`golang-jwt/jwt/v5`、`golang.org/x/crypto/bcrypt`；HTTP 用标准库 `net/http`（Go 1.22+ 增强路由）
- 前端：Tailwind CSS v4、shadcn/ui（Radix 原语，源码进仓库）、TanStack Query v5、TanStack Table v8、React Hook Form + Zod、lucide-react
**Storage**: PostgreSQL 17（原生进程）；应用产物与版本存本地目录 `/var/lib/appdock/`
**Testing**: `go test`（单测+httptest 集成）、`go vet`；前端 `tsc --noEmit` + `vitest` + `vite build`；发布链路 E2E 脚本；OpenCode 真机连接验收
**Target Platform**: Linux x86_64 单机，systemd 原生进程，服务器离线
**Project Type**: web-service（单二进制多模块）+ 两个前端工程（门户、应用模板）
**Performance Goals**: SC-002 发布 ≤60s 生效；SC-004 回滚 ≤10s；SC-006 页面打开 ≤2s
**Constraints**: 无容器运行时；服务器零出网；服务器端零构建；组件数最小化
**Scale/Scope**: ≤50 用户、≤100 应用（spec 假设）

## Constitution Check

| 原则 | 是否符合 | 说明 |
|------|---------|------|
| I 规格先行 | ✅ | 本 plan 待用户确认后才进入 tasks/实现 |
| II 离线优先 | ✅ | 全部依赖为可搬运物料：Go 静态二进制、PG 便携二进制、PostgREST 静态二进制；前端构建全部在开发机 |
| III 单机无容器 | ✅ | 仅 3 个 systemd 服务：appdock、postgresql、postgrest；不引入 nginx/Docker（见决策 2） |
| IV 权限从简 | ✅ | 两角色、直发上架；JWT claim 契约标准化，SSO 升级路保留 |
| V 复用优先 | ✅ | Go/PG/PostgREST/go-sdk/shadcn/Radix/TanStack 全部宽松许可证、无功能墙 |
| VI 文档即仓库 | ✅ | plan/tasks/contracts 全部入 specs/；汇报引用编号 |

## Key Decisions

### D1. 前端组件库：shadcn/ui + Tailwind v4（门户与应用模板统一）★用户重点关注

**业界参考（别人怎么弄的）**：
- AI 应用生成器的事实标准：Lovable 生成 Vite+React+TS+Tailwind+shadcn/ui；v0 固定 Next+React+Tailwind+shadcn/ui；Bolt 默认 React。shadcn/ui 2025 年底超 10 万 star 居 UI 库首位，Tailwind 2026 年初月下载超 7500 万。
  参考：https://travnikov.dev/blog/ai-tools-default-react-stack/ 、https://joylo.ai/blog/ai-app-builder-tech-stacks-compared
- **NocoBase 3 前端从 AntD+Formily 整体迁移至 shadcn + Tailwind + Base UI + TanStack Table/Query + React Hook Form**，官方约束"基础组件使用 shadcn"，组件经 shadcn UI Registry 分发"供 Agent 按需取用、修改和组合"。
  参考：https://docs.nocobase.com/zh-CN/core/extension-development/frontend-components/ 、https://gitee.com/nocobase/nocobase
- Supabase Studio：Next.js + Tailwind + Radix 原语组件路线。
  参考：https://supabase.com/blog/supabase-studio

**选它的因果链**：本平台前端代码主要由 OpenCode Agent 生成 → Agent 对组件的"可读取、可修改"能力决定生成质量 → shadcn 组件源码直接在仓库里（copy-in），Agent 能打开组件本体改样式改行为，不依赖黑盒组件 API 文档；且 LLM 训练语料中该组合占比最高，生成正确率最好。

**对比与落选理由**：

| 候选 | 优势 | 落选理由 |
|------|------|---------|
| **shadcn/ui + Tailwind（选定）** | Agent 最熟、源码可改、门户/模板同一套组件资产、生态第一 | 需要自己组装表格/表单高级模式（用 TanStack 补齐，NocoBase 同款做法） |
| Ant Design 5/6 | 中文企业后台成熟、Table/Form 开箱即用 | 组件黑盒+CSS-in-JS，Agent 只能查 API 不能改本体；NocoBase 正是从它迁走的；与模板栈分裂成两套组件体系 |
| MUI | 全球生态大 | Material 风格与国内内部工具审美不符；包体大；同样黑盒 |
| Arco/Semi（字节/抖音） | 中文文档好 | AI 语料占比远低于 shadcn；Agent 生成质量风险 |

**配套**：表格 TanStack Table v8、服务端状态 TanStack Query v5、表单 React Hook Form + Zod、图标 lucide-react、路由 React Router。门户与模板共享一份 `ui/` 组件源码（模板从门户仓库复制初始化）。

### D2. 进程拓扑：3 个 systemd 服务，Go 承载全部 HTTP

`appdock`（Go 单二进制）+ `postgresql` + `postgrest`。Go 内嵌门户静态资源（go:embed），并负责：应用静态文件服务（版本目录+软链）、`/rest/*` 反向代理到 PostgREST（标准库 httputil.ReverseProxy）、开发机跨域 CORS、TLS（用户提供的内网证书）。
**放弃 nginx**：≤50 用户规模下 Go 静态服务与反代能力足够；少一个组件=少一份离线物料与配置（Constitution III）。将来流量上来再加 nginx 只是前置一层，无架构变更。

### D3. 应用数据隔离：每应用独立 schema + 独立数据库角色（GRANT 隔离）

- 每应用建 `app_<slug>` schema 与同名 NOLOGIN 角色；平台以管理连接执行 DDL，并 `ALTER DEFAULT PRIVILEGES` 使新表自动授予该角色 SELECT/INSERT/UPDATE/DELETE。
- 数据访问令牌 JWT 的 `role` claim = `app_<slug>`，PostgREST 据此 SET ROLE；角色对他人 schema 无 USAGE → **跨应用隔离由数据库权限硬保证**，不依赖每条 RLS 写对。
- 行级 RLS（按创建人过滤）属 Non-Goal，M1 不做。
- 对比落选：共享角色+RLS（一条 policy 写错全平台泄露）；每应用独立数据库（连接/备份/运维成本随应用数线性膨胀）。

### D4. PostgREST 动态暴露应用 schema

`db-pre-config` 指向 SQL 函数，从 `platform.apps` 读已上架应用生成 `pgrst.db_schemas`；平台在建表/发布后执行 `NOTIFY pgrst, 'reload config'` 与 `'reload schema'` 刷新。新应用上线零配置文件改动。
参考：https://www.postgrest.org/en/stable/references/configuration.html

### D5. MCP：官方 go-sdk，无状态 streamable HTTP；文件字节不过 LLM 上下文

- 端点 `POST /mcp`，API Key 认证（哈希入库、可吊销、绑定用户与其应用范围）；go-sdk v1.7+ 同时支持新旧规范，兼容 OpenCode 当前协议版本（实现首批任务真机验证）。
- **上传设计（关键）**：`create_upload` 工具返回一次性上传 URL+token → Agent 按 Skill 指引用 `curl` 直传 zip（字节走 HTTP，不进 LLM 上下文）→ `publish_app(upload_id)` 完成发布。50MB 包若走工具参数 base64 会撑爆 Agent 上下文，故弃用。
- 工具清单（16 个，5 组）见 contracts/mcp-tools.md（阶段3 一并产出）。

### D6. 发布流水线：临时目录解压 → 校验 → 原子落位 → 软链切换

zip 上传后解压到临时目录 → 校验 app.json/入口/大小/表归属 → `rename` 原子移动到 `versions/<n>/` → 写 `app_versions` → 切 `current` 软链 → NOTIFY 刷新。同一应用互斥锁串行发布；任何一步失败不影响 current 指向。回滚=改软链+DB 记录，秒级。版本 GC 保留最近 10 版（current 与最新版永不清理）。

### D7. 认证：bcrypt + HS256 JWT（与 PostgREST 共享密钥），三种凭据一条契约

- 门户会话 token：`role=portal`（无数据库角色权限，仅调管理 API）。
- 应用数据 token：打开应用时由会话换发，`role=app_<slug>`、`app_id=<slug>`、短有效期；门户经 postMessage 交给 iframe。
- MCP API Key：长期凭据仅用于 MCP，服务端映射到用户身份。
- claim 契约 `{sub, role, app_id, exp, iat}` 一次定死；将来接 SSO 只换签发方与验签方式（JWKS），应用零改动。
- 登录失败限速：进程内令牌桶（按用户名+IP），无需额外组件。

### D8. PostgreSQL 离线安装物料

首选便携二进制（theseus-rs/postgresql-binaries 的 PG17 tar.xz，解压即用，initdb 由安装脚本执行）；备选 EDB 官方 .run 安装包（支持 unattended 模式）。PostgREST 用官方静态 musl 二进制。安装脚本含预检（架构/glibc/端口/目录权限）。两条路径都写入部署文档，以目标机实测为准。

## Project Structure（文件清单）

```text
appdock/
├── specs/
│   ├── constitution.md                  # 已批准
│   └── 001-app-lifecycle-mvp/
│       ├── spec.md                      # 已确认
│       ├── plan.md                      # 本文件
│       ├── tasks.md                     # 阶段3产出
│       └── contracts/
│           ├── mcp-tools.md             # MCP 工具参数级契约
│           ├── rest-api.md              # 管理面 REST 契约
│           ├── app-manifest.md          # app.json 发布契约
│           └── platform-schema.sql      # platform schema DDL
├── cmd/appdock/main.go                  # 入口：装配模块、systemd 友好
├── internal/
│   ├── config/config.go                 # env/文件配置
│   ├── store/                           # pgx 连接池、platform 迁移
│   │   ├── store.go
│   │   └── migrations/0001_init.sql
│   ├── auth/                            # 登录/JWT/APIKey/限速
│   │   ├── auth.go, jwt.go, apikey.go, ratelimit.go
│   ├── apps/                            # 应用注册表服务
│   │   └── service.go
│   ├── modeling/                        # 声明式 DDL 生成、角色/schema 供给、NOTIFY
│   │   ├── ddl.go, provision.go
│   ├── publish/                         # 上传会话、校验、版本落位、软链、回滚、GC
│   │   ├── upload.go, validate.go, release.go
│   ├── datatoken/                       # 应用数据 token 换发
│   ├── mcpserver/                       # go-sdk 装配与 16 个工具 handler
│   │   ├── server.go, tools_*.go
│   ├── web/                             # 静态托管、/rest 反代、CORS、TLS
│   │   └── router.go
│   └── audit/audit.go
├── web/portal/                          # 门户+管理面（Vite React TS Tailwind shadcn）
│   ├── src/{pages,components/ui,lib}/
│   └── vite.config.ts                   # 构建产物供 go:embed
├── template/app/                        # 应用脚手架（同栈 + 平台 SDK + base path 约定）
│   ├── src/lib/platform.ts              # 平台 SDK：token、数据访问封装
│   └── app.json                         # 发布契约样例
├── skill/                               # 开发接入包源
│   ├── SKILL.md, conventions.md
│   └── mcp-config.json.tmpl
├── deploy/
│   ├── appdock.service, postgrest.service, postgresql.service
│   ├── postgrest.conf
│   ├── install.sh                       # 离线安装（预检+initdb+迁移+起服务）
│   └── offline-manifest.md              # 离线物料清单与搬运步骤
└── docs/quickstart.md
```

**Structure Decision**: 单 Go module 单二进制（模块=internal 包），两个独立前端工程但共享组件栈；契约文件独立成 contracts/ 供 Agent 与人共同消费。全新仓库，无存量代码兼容问题。

## 核心数据结构与接口契约（摘要，参数级定义在 contracts/，阶段3 一并产出）

**platform schema 表**：`users`（bcrypt 哈希/角色/禁用/首登改密）、`api_keys`（key 哈希/吊销）、`apps`（slug 唯一/归属/状态/current_version）、`app_versions`（版本号/通道/manifest jsonb/路径）、`app_tables`（建模元数据镜像，供校验与 Agent 上下文）、`upload_sessions`（一次性上传凭据）、`audit_logs`（操作人/动作/对象/结果）。

**凭据契约**：JWT `{sub, role: portal|app_<slug>, app_id, exp, iat}`，HS256，密钥 ≥32 字符仅存 env 文件（600 权限）。

**发布契约 app.json**：`{name(slug), displayName, version(semver), icon, entry, description, tables[]}`；zip ≤50MB；tables 声明必须 ⊆ 该应用已建表。

**MCP 工具（16）**：docs：get_guide；app：create_app / list_my_apps；schema：create_table / add_column / list_tables / describe_table；data：query_records / insert_records / update_records / delete_records；publish：create_upload / publish_app / list_versions / rollback_app；debug：get_logs。

**管理面 REST（会话认证）**：login / me / users(admin) / apps CRUD / apps:slug/token（换发数据 token）/ apps:slug/versions / rollback / unpublish / uploads(multipart，网页通道) / skillpack(zip 下载) / keys / audit(admin)。

**数据面**：`/rest/*` → PostgREST，`Accept-Profile: app_<slug>` + 应用数据 token；本地开发 CORS 白名单由配置指定。

## 对现有模块的兼容性影响

全新项目，无存量代码。外部兼容点：
1. **OpenCode MCP 协议版本**：go-sdk 多规范兼容，首批任务含真机连接验证（最高优先风险）。
2. **PostgREST 版本**：锁定离线物料中的实测版本，升级走物料更新流程。
3. **浏览器**：面向现代 Chromium/Firefox，iframe + postMessage 传 token 需同源策略配合（同域路径路由天然满足）。

## 潜在风险与回滚方式

| # | 风险 | 缓解 | 回滚 |
|---|------|------|------|
| R1 | OpenCode 与 go-sdk 协议协商失败 | 实现第一批即真机验证；go-sdk 支持 2025 系旧规范 | 切换 SDK 服务端规范版本配置 |
| R2 | PostgREST schema cache 刷新失败/延迟 | 发布流水线内置 reload 确认；失败则发布报错不留半成品 | systemctl restart postgrest（秒级） |
| R3 | DDL 生成器范围失控 | M1 仅 create_table/add_column，类型白名单；改列/删列不做 | 功能开关关闭建模工具 |
| R4 | 发布中断产生半成品版本 | 临时目录+原子 rename+最后切软链；current 永远指向完整版本 | 软链指回上一版（=回滚功能本身） |
| R5 | PG 便携二进制在目标机不可用 | 双物料路径（便携/EDB）；install.sh 预检 | 换备选物料重装（数据目录保留） |
| R6 | 磁盘被版本/上传撑满 | 50MB 上限+版本 GC+水位告警 | 清理脚本；发布拒绝并明示原因 |
| R7 | JWT 密钥泄露 | env 600 权限、不入仓库；文档含轮换步骤 | 换密钥+全员重登（M1 可接受） |
| R8 | 平台自身升级失败 | platform 迁移仅 expand-only；二进制无状态 | 换回旧二进制即完成回滚 |

## Complexity Tracking

无 Constitution 违例，本节无条目。

## Actual Deviations *(Converge 阶段回写，2026-12-31)*

实现与 plan 的偏差汇总（详细过程与编号①–㉒见 tasks.md 执行记录）：

| 决策 | 实际偏差 | 理由 |
|------|---------|------|
| D1 前端 | 无偏差：shadcn/ui + Tailwind 4 + TanStack + RHF/Zod 按计划落地；门户 vitest 36 用例、模板 14 用例 | — |
| D2 拓扑 | ①embed.go 位于 web/portal/（go:embed 不能跨父目录）；unit 安装名加 appdock- 前缀避免与发行版 postgresql.service 冲突；启动顺序定为 PG→appdock（迁移建 authenticator）→PostgREST；数据目录默认 /opt/appdock/data/apps（install.sh PREFIX 化，非 /var/lib/appdock） | 功能等价；部署自洽 |
| D3 隔离 | authenticator 为 LOGIN NOINHERIT，由启动迁移幂等前置创建（③）；补 GRANT app_<slug> TO authenticator（⑤）；trust 免密仅限回环（单机简化认证边界写入 quickstart） | PostgREST SET ROLE 机制要求 |
| D4 动态暴露 | **契约修订⑫**：pre_config 暴露全部已注册应用 schema（含 draft），数据 token 门禁改为 published 全员 / draft 仅 owner/admin | 原契约与 US2 开发期预览矛盾；暴露≠授权，安全结果不变 |
| D5 MCP | go-sdk 定版 v1.9.1；错误载体为 CallToolResult.IsError+文本 JSON（⑩，SDK 行为）；upload_url 绝对化依赖 APPDOCK_PUBLIC_URL（⑮，install.sh 默认写入）；get_logs server 日志为进程内环形缓冲 500 条（㉑，持久化归 journald）；jsonschema tag 禁 WORD= 片段（㉑） | SDK 约束与无状态 HTTP 架构 |
| D6 发布 | 500MB 解压总量护栏（⑯，zip bomb 加固）；暂存包成败均消费（⑰）；publish 出参增 disk_warning（㉑，契约扩展，明示告警不静默失败） | 安全加固与 spec Edge Case 落实 |
| D7 认证 | 一人一 key=签发即轮换（⑬）；禁止禁用自己（⑦）；审计 REST 放 auth 包（⑳，store→audit 单向依赖防环）；SDK Profile 前缀 app_（⑭） | 防死锁/防自锁/依赖方向 |
| D8 PG 物料 | **theseus GNU/musl 双路径实测失败**（glibc 2.36 / 缺 musl loader）→ 改 zonky 17.12.0（glibc≥2.17）；zonky 无 psql/createdb → 直接用 initdb 自带 postgres 维护库（④）；EDB 备选未启用 | 目标机实测为准（plan 既定原则） |
| 其他 | lockfile 不入库→npm 依赖快照（②，T029 脚本化）；Makefile test -p 1（⑧，共享 PG 防跨包清场干扰）；appView 增 owner_name（⑱，US4 元信息要求）；root+systemd 生产路径 VM 无法实测（㉒，--no-service 全链路已实测） | 工程约束与环境限制 |
