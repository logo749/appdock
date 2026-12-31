# Tasks: AppDock MVP（001-app-lifecycle-mvp）

**Spec**: [spec.md](./spec.md)（已确认） | **Plan**: [plan.md](./plan.md)（已确认） | **Date**: 2026-12-30
**约定**：[P]=可与同组任务并行；[USn]=溯源用户故事；每批执行 1–2 个任务，跑验证命令后汇报申请下一批；✅=已完成并验证；⊘=用户豁免。
**测试环境**：集成测试需开发机 PostgreSQL（zonky PG 17.12 便携实例，端口 5434，`APPDOCK_TEST_DSN=postgres://appdock_admin@127.0.0.1:5434/postgres?sslmode=disable`；未设置时集成用例 skip，Checkpoint 必须实跑）。注意：VM 会话间后台进程可能被回收，跑集成测试前先 `offline/pg17/bin/pg_ctl -D .pgtest/data -o "-p 5434 -h 127.0.0.1 -k /tmp" -l .pgtest/log start`。
**用户指示（2026-12-30）**：每个 task 完成后做端到端验证；OpenCode 相关验证（T009）豁免。
**用户指示（2026-12-31）**：“推进，不用问我了”——授权连续执行剩余批次（B9–B22），不再逐批申请确认；每批仍须验证+推送+回写。

## Phase 0: Setup

| 编号 | 任务 / 目标文件 | 前置 | 完成标准 | 验证命令 |
|------|----------------|------|----------|----------|
| T001 ✅ | Go 工程骨架：`go.mod`、`cmd/appdock/main.go`（最小启动+优雅退出）、`internal/config/config.go`（env 加载）、`Makefile`（build/test/vet/e2e） | — | 二进制可启动读取配置并监听端口；构建/静态检查通过 | `make build && make vet` |
| T002 ✅ [P] | 门户前端工程：`web/portal/`（Vite7+React19+TS+Tailwind4+shadcn 初始化+TanStack Query+Router+RHF/Zod，`package.json` 含 `check` 脚本）、`internal/web/embed.go`（go:embed 产物） | T001 | 前端类型检查/测试/构建通过；Go 二进制内嵌并可访问门户占位页 | `cd web/portal && npm run check`；`make build` |
| T003 ✅ [P] | 应用模板工程：`template/app/`（同栈初始化、`vite.config.ts` base path 约定、`app.json` 样例、`src/lib/platform.ts` 骨架） | T001 | 模板独立构建通过，产物结构符合 app-manifest 契约 | `cd template/app && npm run check` |
| T004 ✅ [P] | 部署骨架：`deploy/{appdock,postgresql,postgrest}.service`、`deploy/postgrest.conf`、`deploy/install.sh`（预检段）、`deploy/offline-manifest.md`（物料清单初版） | T001 | 脚本语法通过；unit 文件通过校验；物料清单含来源/版本/校验和栏位 | `bash -n deploy/install.sh`；`systemd-analyze verify deploy/*.service`（无 systemd 则文档记录人工检查） |

## Phase 1: Foundational（阻塞所有 US）

| 编号 | 任务 / 目标文件 | 前置 | 完成标准 | 验证命令 |
|------|----------------|------|----------|----------|
| T005 ✅ | 存储层：`internal/store/store.go`（pgx 池）、`internal/store/migrations/0001_init.sql`（执行 contracts/platform-schema.sql）、迁移执行器；开发机安装测试 PG | T001 | 迁移幂等可重跑；platform 全部表/索引/函数就位 | `APPDOCK_TEST_DSN=... go test ./internal/store -v` |
| T006 ✅ | 认证核心：`internal/auth/{jwt.go,auth.go,ratelimit.go}`（bcrypt、HS256 签发/校验、claim 契约、令牌桶限速） | T005 | JWT 往返/过期/篡改拒绝/限速单测全过；claim 与 contracts/rest-api.md 一致 | `go test ./internal/auth -v` |
| T007 ✅ | Web 路由骨架：`internal/web/router.go`（/api 健康检查、门户静态、`/rest/*` 反代 PostgREST、CORS 白名单、统一错误格式、鉴权中间件） | T002,T006 | httptest：未认证 401 统一格式；CORS 预检正确；反代透传 Profile 头 | `go test ./internal/web -v` |
| T008 ✅ | MCP 骨架：`internal/mcpserver/server.go`（go-sdk 装配、POST /mcp、API Key 认证）、`tools_docs.go`（get_guide）、`internal/mcpserver/client_test.go`（脚本客户端握手） | T006,T007 | 脚本客户端完成握手+tools/list+get_guide 调用；错误码符合契约 | `go test ./internal/mcpserver -v` |
| T009 ⊘ | **R1 真机验证（用户豁免 2026-12-30）**：OpenCode 真机连接验证跳过 | T008 | 协议层验证由 T008 脚本客户端 + T025 E2E 覆盖；SC-001 的 Agent 工作流以脚本 MCP 客户端模拟验收，最终建议用户环境复核 | —（豁免，见执行记录） |

## Phase 2: US1 账号与登录 [US1]（FR-001/002/011）

| 编号 | 任务 / 目标文件 | 前置 | 完成标准 | 验证命令 |
|------|----------------|------|----------|----------|
| T010 ✅ | 账号 REST：`internal/auth/handlers.go`、`internal/store/users.go`（login/me/change-password、admin 建号/重置/禁用、初始管理员+首登强制改密） | T005–T007 | US1 场景 1/3/4 集成测试通过；禁用即时生效 | `APPDOCK_TEST_DSN=... go test ./internal/auth -run TestUS1 -v` |
| T011 ✅ [P] | 审计：`internal/audit/audit.go`、`internal/store/audit.go`（登录/账号管理动作落 audit_logs） | T005 | 审计写入断言通过；含操作人/时间/对象/结果 | `go test ./internal/audit -v` |
| T012 ✅ | 门户登录与用户管理页：`web/portal/src/pages/{Login,Users}.tsx`、`src/lib/api.ts`（会话存储、401 统一跳登录） | T010 | 页面构建通过；手动走通建号→登录→改密 | `cd web/portal && npm run check` |

**Checkpoint US1（Independent Test）**：管理员建号 → 新用户登录成功 → 未登录访问门户/API/数据接口被拒 → 连续错密被限速。对应 US1 全场景、SC-003（未认证部分）。

## Phase 3: US2 Agent 接入与开发 [US2]（FR-003/004/005/006/007）

| 编号 | 任务 / 目标文件 | 前置 | 完成标准 | 验证命令 |
|------|----------------|------|----------|----------|
| T013 ✅ | 应用注册：`internal/apps/service.go`（slug 校验/唯一/归属）、REST handlers、`mcpserver/tools_app.go`（create_app/list_my_apps） | T008,T010 | 重名 409；非本人应用操作 403；REST 与 MCP 行为一致 | `go test ./internal/apps ./internal/mcpserver -run TestApp -v` |
| T014 ✅ | 建模引擎：`internal/modeling/{provision.go,ddl.go}`（schema+角色+默认权限供给；create_table/add_column 类型白名单；app_tables 元数据；NOTIFY reload） | T013 | 真 PG：建表成功、app 角色仅能访问本 schema、跨 schema 拒绝；DDL 注入用例被拒 | `APPDOCK_TEST_DSN=... go test ./internal/modeling -v` |
| T015 ✅ | MCP schema+data 工具：`mcpserver/{tools_schema.go,tools_data.go}`（create_table/add_column/list_tables/describe_table；query/insert/update/delete 经内部 PostgREST 通道，参数契约见 contracts/mcp-tools.md） | T014 | 8 工具集成测试通过；update/delete 强制非空 filter；limit 上限生效 | `go test ./internal/mcpserver -run TestSchemaTools\|TestDataTools -v` |
| T016 ✅ | 数据 token 换发与隔离：`internal/datatoken/token.go`、router 集成（会话→app token→/rest→PostgREST） | T014,T007 | 跨应用访问 100% 拒绝（SC-003）；token 过期拒绝 | `APPDOCK_TEST_DSN=... go test ./internal/datatoken ./internal/web -run TestIsolation -v` |
| T017 ✅ | 接入包与凭据：`internal/auth/apikey.go`、skillpack handler（zip：SKILL+conventions+模板+含 key 的 mcp-config）、`web/portal/src/pages/Keys.tsx`、`skill/{SKILL.md,conventions.md,mcp-config.json.tmpl}` | T013 | zip 内容完整；key 吊销后 MCP 调用被拒（US2 场景 5）；一人一 key | `go test ./internal/auth -run TestSkillpack\|TestAPIKey -v` |
| T018 ✅ | 模板 SDK：`template/app/src/lib/platform.ts`（postMessage 取 token、数据 CRUD 封装、Accept-Profile）、示例 CRUD 页、本地 dev CORS 联调 | T016,T003 | 本地 `npm run dev` 预览可对本应用数据增删改查（US2 场景 4） | `cd template/app && npm run check`；手动预览联调 |

**Checkpoint US2（Independent Test）**：全新账号下载接入包 → Agent（脚本客户端模拟，T009 豁免）连接 → 建应用建表 → 基于模板生成页面 → 本地预览 CRUD。对应 US2 全场景、SC-001（前半程）。

## Phase 4: US3 双通道发布 [US3]（FR-008/009）

| 编号 | 任务 / 目标文件 | 前置 | 完成标准 | 验证命令 |
|------|----------------|------|----------|----------|
| T019 ✅ | 上传通道：`internal/publish/upload.go`（upload_sessions、一次性 URL/token、≤50MB）、REST `POST /api/uploads`（网页 multipart）与 MCP create_upload | T013 | 超限 413；token 一次性/过期拒绝；两通道共用 Service | `go test ./internal/publish -run TestUpload -v` |
| T020 ✅ | 发布校验：`internal/publish/validate.go`（app.json 契约、入口存在、tables⊆本应用、zip-slip/软链防护） | T019 | contracts/app-manifest.md 全部非法用例 100% 拒绝且带原因（SC-007） | `go test ./internal/publish -run TestValidate -v` |
| T021 ✅ | 发布落位：`internal/publish/release.go`（临时目录→原子 rename→versions 表→软链切换→NOTIFY；每应用互斥）、MCP publish_app | T020 | 并发发布串行；中断不破坏 current；发布 ≤60s 生效（SC-002） | `go test ./internal/publish -run TestRelease -v` |
| T022 ✅ | 应用静态托管：`internal/web/router.go`（`/apps/<slug>/` → current 软链，缓存策略） | T021 | 发布后 URL 可访问；回滚后内容切换；路径穿越拒绝 | `go test ./internal/web -run TestAppStatic -v` |
| T023 ✅ | 门户发布页：`web/portal/src/pages/{AppUpload,AppVersions}.tsx`（拖拽上传、版本历史展示） | T021,T012 | 网页通道发布成功；与 MCP 通道同包结果一致（US3 场景 2） | `cd web/portal && npm run check`；手动双通道对照 |

**Checkpoint US3（Independent Test）**：同一 zip 分别经 MCP/网页发布 → 门户均可打开且行为一致；五类非法包全部被拒并明示原因。对应 US3 全场景、SC-002/007。

## Phase 5: US4 门户展示与使用 [US4]（FR-010）

| 编号 | 任务 / 目标文件 | 前置 | 完成标准 | 验证命令 |
|------|----------------|------|----------|----------|
| T024 ✅ | 门户主页：`web/portal/src/pages/{Home,AppView}.tsx`（应用列表+元信息+搜索、iframe 容器、postMessage token 握手） | T022,T016 | 列表展示已上架应用；点开可用；token 不经 URL 传递 | `cd web/portal && npm run check`；手动走查 |
| T025 ✅ | E2E 脚本：`scripts/e2e.sh`（建号→登录→建应用→建表→上传发布→门户列表→数据 CRUD→跨应用拒绝→回滚〔B19 已补入〕） | T024 | 脚本全绿；作为后续每批回归入口 | `make e2e` |

**Checkpoint US4（Independent Test）**：两个应用各自录数据互不可见；完整闭环脚本通过。对应 US4 全场景、SC-001/003/006 初验。

## Phase 6: US5 版本与回滚 [US5]（FR-009）

| 编号 | 任务 / 目标文件 | 前置 | 完成标准 | 验证命令 |
|------|----------------|------|----------|----------|
| T026 ✅ | 回滚与 GC：`internal/publish/release.go`（rollback、保留 10 版 GC）、MCP rollback_app、REST rollback、门户回滚按钮 | T021,T023 | 回滚 ≤10s 生效（SC-004）；GC 永不删 current/最新版；操作落审计 | `go test ./internal/publish -run TestRollback\|TestGC -v` |

**Checkpoint US5**：v1→v2→回滚 v1，门户行为恢复且审计可查。✅ 达成（B19：E2E 回滚段实证静态内容秒级恢复 v1；审计落库由 TestRollback 计数核验，审计页 UI 属 T027）。

## Phase 7: US6 下架与审计 [US6]（FR-010/011）

| 编号 | 任务 / 目标文件 | 前置 | 完成标准 | 验证命令 |
|------|----------------|------|----------|----------|
| T027 ✅ | 下架/上架与审计页：`internal/apps/service.go`、REST、`web/portal/src/pages/Audit.tsx`（admin） | T024,T011 | 下架即从门户消失、数据保留、可重新上架；审计页可查五类操作 | `go test ./internal/apps -run TestUnpublish -v`；`npm run check` |

**Checkpoint US6**：下架→列表消失→数据仍在→重新上架；管理员审计页核对记录。✅ 达成（B20：E2E 下架段实证列表隐藏/版本数据保留/token 门禁收紧/重新上架恢复；审计 action+actor 过滤恰 1 条且操作人已解析；审计页 UI 5 用例通过）。

## Phase 8: Polish

| 编号 | 任务 / 目标文件 | 前置 | 完成标准 | 验证命令 |
|------|----------------|------|----------|----------|
| T028 ✅ | get_logs 工具与磁盘水位：`mcpserver/tools_debug.go`、`internal/publish/disk.go`（告警阈值、发布明示告警） | T021 | 本人应用发布日志可查；水位告警触发用例通过 | `go test ./internal/mcpserver ./internal/publish -run TestLogs\|TestDisk -v` |
| T029 ✅ [P] | 离线安装定稿：`deploy/install.sh`（initdb+迁移+起服务+初始管理员）、`deploy/offline-manifest.md`、`docs/quickstart.md` | T004,T005 | 干净目录演练全流程成功（模拟断网：物料本地化） | `bash -n deploy/install.sh`；干净目录安装演练 |
| T030 ✅ | 全量验收与回写：`docs/verification/m1-acceptance.md`（SC-001~007 逐条证据）、spec/plan 状态回写 | T009–T029 | 7 条 SC 全过或残留项明示（T009 豁免已记录）；Converge 完成 | `make e2e` + 验收清单人工核对 |

## FR 覆盖矩阵（门禁：无遗漏、无孤儿任务）

| FR | 任务 | FR | 任务 |
|----|------|----|------|
| FR-001 | T010 | FR-007 | T015,T016 |
| FR-002 | T006,T010,T012 | FR-008 | T019–T023 |
| FR-003 | T017 | FR-009 | T021,T026 |
| FR-004 | T008,T013,T015,T019,T021,T026,T028 | FR-010 | T022,T024,T027 |
| FR-005 | T013 | FR-011 | T011,T027 |
| FR-006 | T014,T015 | FR-012 | T004,T029 |

## 执行批次建议（阶段4 默认每批 1–2 任务）

B1: T001 ✅ → B2: T002+T003 ✅ → B3: T004+T005 ✅ → B4: T006 ✅ → B5: T007+T008 ✅ → B6: T009（已豁免跳过）→ B7: T010+T011 ✅ → B8: T012 ✅（US1 Checkpoint 达成）→ B9: T013 ✅ → B10: T014 ✅ → B11: T015+T016 ✅ → B12: T017 ✅ → B13: T018 ✅（US2 Checkpoint 达成）→ B14: T019+T020 ✅ → B15: T021 ✅ → B16: T022+T023 ✅（US3 Checkpoint 达成）→ B17: T024 ✅ → B18: T025 ✅（US4 Checkpoint 达成）→ B19: T026 ✅（US5 Checkpoint 达成）→ B20: T027 ✅（US6 Checkpoint 达成）→ B21: T028 ✅ + T029 ✅ → B22: T030 ✅（终验通过，Converge 完成）

## 执行记录

### B1 / T001（2026-12-30）✅
- 交付：go.mod（go 1.26.0）、cmd/appdock/main.go、internal/config/{config,config_test}.go、Makefile、.gitignore、scripts/e2e.sh（初始冒烟版，T025 扩展）。
- 验证：`make build` ✅；`make vet` ✅；`make test` ✅（config 5 用例）；`make e2e` ✅（构建→启动→/api/health 200 {"status":"ok"}→SIGTERM 优雅退出 exit 0）。
- 环境备忘：开发机 Go 升级为 1.27.5（~/sdk/go，go-sdk 要求 ≥1.26）；Node v22.24.0；E2E 脚本自动选空闲端口（18080 被占用问题已修复）。
- 豁免记录：T009 OpenCode 真机验证经用户指示跳过；协议层由 T008 脚本客户端覆盖，SC-001 以脚本 MCP 客户端模拟 Agent 工作流验收。
- commit：e7467d3

### B2 / T002+T003（2026-12-30）✅
- T002 交付：web/portal 完整工程（Vite 7.3.8 + React 19 + TS + Tailwind 4 + shadcn/ui 组件 button/card/input/table + TanStack Query/Table + Router + RHF/Zod + vitest）；embed.go 位于 web/portal/（go:embed 不能跨父目录，与 plan 的 internal/web/embed.go 位置偏差，功能等价）；main.go 挂载门户；e2e.sh 增加门户内嵌与 SPA 回退断言。
- T003 交付：template/app 同栈工程；vite base 随 app.json name（验证产物资源路径为 /apps/demo-app/assets/…）；platform.ts 骨架（postMessage 握手 + 鉴权/Profile 头请求）；app.json 样例。
- 验证：两工程 `npm run check` 全过（tsc + vitest 2/5 用例 + vite build）；`make build/vet/test` ✅；`make e2e` ✅（health + 门户首页 + /login SPA 回退 + 优雅退出）。
- **偏差记录（lockfile）**：package-lock.json（各约 138KB）不入库（超出连接器单文件推送合理体积）；改由离线物料携带“npm 依赖快照（lockfile + node_modules 缓存）”保证可复现构建，T029 落实；开发机本地保留 lockfile。
- commit：dc8d5fe（T002）、52b32a1（T003）

### B3 / T004+T005（2026-12-30）✅
- T004 交付：deploy/{appdock,postgresql,postgrest}.service、postgrest.conf（db-pre-config 指向 platform.postgrest_pre_config，匿名拒绝）、install.sh（--check 预检：OS/arch/systemd/端口/物料，APPDOCK_PORTS 可覆盖供测试）、offline-manifest.md（含 sha256）。
- T005 交付：internal/store/store.go（pgx v5.14.1 池 + 内嵌迁移 + 幂等迁移器 + authenticator 角色前置）、migrations/0001_init.sql（契约 DDL）、store_test.go（3 集成用例）。
- **PG 选型实测**：theseus GNU 构建需 glibc≥2.36（开发机 2.35 失败）→ musl 构建需未捆绑的 /lib/ld-musl 加载器 → 改用 **zonky embedded-postgres-binaries 17.12.0**（Maven Central，glibc≥2.17，实测可用）。PostgREST 定版 **v18.0**（静态，要求 PG≥15 满足）。详见 offline-manifest.md。
- **实现注记**：① authenticator 为 LOGIN NOINHERIT（PostgREST 需登录，SET ROLE 切换应用角色）；迁移幂等前置创建，密码由 install.sh（T029）设置。② zonky 精简包无 psql/createdb，建库改由 appdock 二进制/initdb 后 SQL 完成（T029）。③ 建模引擎需补 GRANT app_<slug> TO authenticator（契约供给模板未列，T014 落实）。
- 验证：`APPDOCK_TEST_DSN=... go test ./internal/store -v` ✅（TestMigrateIdempotent/TestSchemaObjects/TestPreConfig 全过，真实 PG 17.12）；`bash -n install.sh` ✅；`systemd-analyze verify` 语法通过（/opt 路径不存在告警属未安装预期）；install.sh --check 负路径（8080 被占→FAIL exit 1）与正路径（空闲端口+物料齐备）均符合预期；`make build/vet/test/e2e` 回归 ✅。
- 测试环境备忘：PG 实例 .pgtest/data（gitignore），启动命令 `offline/pg17/bin/pg_ctl -D .pgtest/data -o "-p 5434 -h 127.0.0.1 -k /tmp" -l .pgtest/log start`。
- commit：710870a

### B4 / T006（2026-12-30）✅
- 交付：internal/auth/jwt.go（TokenIssuer：HS256、仅允许 HS256 防算法混淆、exp 必需；Claims{sub=user_id 字符串, role, app_id=slug}；门户 12h / 数据 token 1h）、auth.go（bcrypt + MinPasswordLen=10）、ratelimit.go（令牌桶，NewLoginLimiter=5次/分钟，可注入时钟，闲置桶清理）。
- 依赖：golang-jwt/jwt/v5 v5.4.0、golang.org/x/crypto v0.62.0。
- 验证：`go test ./internal/auth -v` ✅ 11/11（往返×2、过期、篡改、异密钥、alg=none 伪造、短密钥、bcrypt×2、限速爆发/补充/隔离×3）；`make build/vet` ✅；存储层集成回归 ✅（期间发现测试 PG 进程被 VM 回收，重启后全绿——非代码回归，已记录重启命令）；`make e2e` ✅。
- commit：e389b5e

### B5 / T007+T008（2026-12-30）✅
- T007 交付：internal/web/router.go（Router：API/PublicAPI 注册器、RequireAuth 中间件含禁用/强制改密即时检查与豁免路径、CORS 白名单+预检、/rest 反代剥前缀透传 Authorization/Profile/Prefer/查询串、统一 WriteError）；main.go 重构接入 Router；Deps.MCP 挂载 /mcp。
- T008 交付：internal/mcpserver/{server.go,tools_docs.go,client_test.go}（官方 go-sdk **v1.9.1**，Stateless streamable HTTP；Bearer adk_<key> → SHA-256 → KeyAuthenticator 接口（T017 接存储）；get_guide 工具返回开发指南摘要；请求上下文注入 userID 供后续工具使用）。
- 验证：`go test ./internal/web -v` ✅ 8/8（401 统一格式/合法会话/数据 token 拒管理接口/禁用即时/改密门禁+豁免/CORS 正反/反代透传/health+门户）；`go test ./internal/mcpserver -v` ✅ 3/3（进程内握手+tools/list+get_guide、真实 HTTP 无状态会话、无/错 key 401）；全量 `make build/vet/test`（5 包 30 用例）✅；`make e2e` ✅（新增 /mcp 未认证 401 断言）。
- 实现注记：main.go 在 T017 前以 nil KeyAuthenticator 装配 MCP（无 key 请求 401，持 key 请求 503 “认证未就绪”）；T017 接入存储后生效。
- commit：541aab9

### B7 / T010+T011（2026-12-31）✅
- T010 交付：internal/store/users.go（账号 CRUD/UserStatus 实现 web.UserLookup/EnsureInitialAdmin 幂等初始管理员）、internal/auth/handlers.go（login 限速→验密→12h 会话、change-password≥10 清位、me、users 列表/建号/重置/禁用/启用均 admin 门禁；越权拒绝落审计）、internal/auth/context.go（鉴权上下文 helpers 移入 auth，web.UserIDFrom/RoleFrom 委托复用，解 auth↔web 循环依赖）；main.go 接线 store.Open+Migrate+初始管理员+handlers 注册。
- T011 交付：internal/audit/audit.go（Entry/动作常量含后续建模发布类/Recorder 容错：写失败仅记日志不阻断业务）、internal/store/audit.go（Write 落库 + ListAudit action/actor 过滤分页，T027 审计页直接用）。
- **新增 env**：`APPDOCK_INITIAL_ADMIN_PASSWORD`（≥10 字符；仅用户表为空时创建 admin，首登强制改密；install.sh T029 生成传入）。
- **实现注记**：①安全护栏——禁止禁用当前登录账号（防唯一管理员自锁），400 明示；②登录限速先于验密（防暴力探测），同用户名或 IP 任一桶空即 429，成功登录也计数；③登录失败统一"用户名或密码错误"不泄露账号存在性，禁用账号登录提示"账号已禁用"；④admin 门禁按 DB 角色二次校验（JWT role 仅 portal/member 语义），拒绝落 auth.admin_denied 审计。
- **测试缺陷修复**：jwt_test.TestPortalRoundTrip 原写死 2026-12-30 12:00 UTC 签发时间，跨日后 token 自然过期导致误报——改为 time.Now() 相对时间（非代码回归）。
- 验证：`go test ./internal/auth -run TestUS1 -v` ✅ 6/6（建号即登录/改密门禁+豁免/未认证 401 统一格式/用户名+IP 双维限速 429/禁用即时+启用恢复+重置强制改密/审计全链路）；`go test ./internal/audit -v` ✅ 2/2（Recorder 容错+真实 PG 往返过滤分页）；全量回归 7 包 44 用例 ✅；`make e2e` ✅。
- **端到端（真实二进制+真实 PG，curl）**：初始管理员自动创建→首登 must_change=true→未改密访问 /api/users 403 PASSWORD_CHANGE_REQUIRED→改密→建号 carol 201→carol 登录改密 me 200→未认证 401 统一格式→禁用后已签 token 即时 401→错密 3 次 401 后第 4 次 429；DB 审计核对：login ok×2/denied×3、change_password×2、user.create×1、user.disable×1；SIGTERM 优雅退出 ✅。**US1 后端 Checkpoint 达成**（门户页面部分待 T012）。
- commit：50cb6d7
### B8 / T012（2026-12-31）✅ —— US1 Checkpoint 达成
- 交付：web/portal/src/lib/api.ts（localStorage 会话、ApiError 统一解析、401 清会话+整页跳登录；login/change-password 的业务 401 豁免全局跳转，会话过期由 me 查询兜底）；pages/Login.tsx（真实登录，首登强制改密→/change-password）；pages/ChangePassword.tsx（新密≥10+确认一致）；pages/Users.tsx（admin：建号表单 Zod 校验与后端一致、用户表格、重置密码、禁用/启用，禁用自己按钮置灰）；App.tsx（RequireSession 守卫：无 token/me 失败→登录页，must_change→仅 /change-password，与后端门禁一致；Layout 页头导航 admin 见用户管理；退出清会话）。Home.tsx 移除重复页头（由 Layout 提供）。
- **测试修复**：Makefile test 改 `go test -p 1`——auth 与 audit 集成测试共享同一测试 PG，跨包并行互相 TRUNCATE 清场导致偶发失败（B8 全量回归时暴露，单包重跑即绿，属测试隔离问题非代码回归）。
- 验证：`npm run check` ✅（tsc + vitest 10/10：api 4〔Bearer 携带/统一错误/401 跳转/登录 401 不跳〕+ 路由交互 6〔登录页渲染/未登录引导/管理员布局/强制改密引导/登录成功写会话跳改密/429 明确提示〕+ vite build）；`make build/vet` ✅；全量 Go 回归（-p 1）7 包 44 用例 ✅；`make e2e` ✅。
- **端到端（真实二进制+真实 PG）**：门户 index.html 引用新 hash bundle，产物内含"用户管理/修改初始密码/appdock_token"；/users、/change-password SPA 回退 200；US1 全流程复走：首登 must_change=true→改密门禁 403→改密→建号 dave 201→dave 登录改密 me 200→未认证 401→member 访问用户管理 403；审计核对 admin_denied×1/change_password×2/login ok×2/user.create×1；优雅退出 ✅。
- **US1 Checkpoint（Independent Test）达成**：管理员建号→新用户登录→未登录访问被拒（前端引导+后端 401）→连续错密限速（B7 已验）。浏览器交互以组件交互测试覆盖（fireEvent 登录全流程），建议用户环境最终走查。
- commit：cb66f22

### B9 / T013（2026-12-31）✅
- 交付：internal/apps/service.go（Service：slug 正则/展示名 1–40/描述≤200 校验、CONFLICT/NOT_FOUND/FORBIDDEN_APP/VALIDATION 业务错误类型、Get 可见性〔published 全员；draft/unpublished 仅创建者与 admin，他人视同不存在〕、ListVisible、ListMine、RequireManage 管理门禁〔越权落 auth.admin_denied 审计〕、IsAdmin 按 DB 角色）；internal/apps/handlers.go（POST/GET /api/apps、GET /api/apps/{slug}，与 MCP 同 Service，出参含 rest_base/profile）；internal/store/apps.go（CreateApp/AppBySlug/ListVisibleApps/ListMyApps 含 tables_count）；internal/mcpserver/tools_app.go（RegisterAppTools：create_app/list_my_apps + WithUser 导出）；audit 补 ActionAppCreate；main.go 接线 appSvc（REST+MCP 双通道）。
- **契约偏差记录（MCP 错误载体）**：go-sdk v1.9.1 将工具 handler 返回的 error 转为 CallToolResult.IsError=true + 错误文本进 Content（非 JSON-RPC error.data.code）。实现以 apps.Error.Error() 输出统一 JSON {"error":{code,message}} 作为错误文本，Agent 可直接解析 code/message；语义与契约一致，载体为工具结果而非协议层错误。
- **实现注记**：①create_app 的 schema+角色供给副作用按 plan 留待 T014 建模引擎挂接（本任务仅注册元数据）；②进程内 MCP 传输不逐调用透传客户端 ctx，测试身份在 Connect ctx 注入（HTTP 通道由 Handler 按请求注入，行为不受影响）；③store 补 ErrValidation 哨兵（DB CHECK 23514 兜底映射 400）。
- 验证：`go test ./internal/apps ./internal/mcpserver -run TestApp -v` ✅ 3/3（Service 规则：校验×4/冲突/draft 可见性×4/管理门禁×3/列表可见性×3/published 全员/ListMine/审计计数；REST：401/201 出参/409/400/列表/详情 404；MCP 进程内：tools/list 含 app 组/create_app 出参/CONFLICT 与 VALIDATION IsError 文本/list_my_apps）；全量回归（-p 1）8 包 47 用例 ✅；`go build/vet` ✅。
- **端到端（真实二进制+真实 PG，curl）**：初始管理员首登改密→POST /api/apps 注册 helpdesk 201（draft/profile=app_helpdesk/rest_base=/rest）→重复 slug 409→非法 slug 400→列表/详情正确→/mcp 无 key 401→审计核对 app.create ok×1/login ok×2 denied×1/change_password×1→SIGTERM 优雅退出 ✅。
- 杂项：全仓 gofmt 统一补齐文件末尾换行（config/mcpserver/web 等 7 个既有文件，无逻辑变更）。
- commit：50f3b0a、8e35512、32bbd75（代码）；d9820b7、5c8f909、b8630d5（gofmt）

### B10 / T014（2026-12-31）✅
- 交付：internal/modeling/provision.go（Engine.Provision 幂等供给：DO 块查 pg_roles 后 CREATE ROLE app_<slug> NOLOGIN、CREATE SCHEMA IF NOT EXISTS AUTHORIZATION CURRENT_USER、GRANT USAGE、ALTER DEFAULT PRIVILEGES 新表自动授 SELECT/INSERT/UPDATE/DELETE、既有表补授权、**GRANT app_<slug> TO authenticator**〔B3 注记⑤落实〕、NOTIFY reload config/schema）；internal/modeling/ddl.go（CreateTable/AddColumn/ListTables/DescribeTable/RestExample：表名列名 ^[a-z][a-z0-9_]{0,62}$ 正则、9 类型白名单、1–30 列、default 按类型安全渲染〔数值/布尔严格字面量正则，字符串单引号翻倍+显式转型，jsonb 先 json.Valid〕、自动补 id IDENTITY PK 与 created_at〔显式同名列除外〕、DDL+app_tables 镜像同事务、42P07/23505→CONFLICT、42701→CONFLICT、42P01→NOT_FOUND、审计 model.create_table/add_column）。
- 挂接：apps.Service 增 SetProvisioner 回调（避免 apps↔modeling 循环依赖），Create 注册成功后供给 schema/角色；供给失败返回 INTERNAL 明示（slug 已占用需管理员介入，M1 不做自动回收）；main.go 装配 modeling.NewEngine(st.Pool, rec).Provision。
- 验证：`APPDOCK_TEST_DSN=... go test ./internal/modeling -v` ✅ 3/3（供给幂等+schema/role/authenticator 成员资格+SET ROLE 本 schema 读写成功/跨 schema 与 platform 均 42501 拒绝〔双向〕；建表：非法表名×5 含注入/非法列定义×4/31 列/非法默认值/自动列/identity 主键/默认值与 unique 生效/重复 CONFLICT/显式 id 保留/审计×2；增列：成功/重复 CONFLICT/无表 NOT_FOUND/注入 VALIDATION/列表与描述/app 角色写新列/审计×1）；全量回归（-p 1）9 包 50 用例 ✅；`go build/vet` ✅。
- **端到端（真实二进制+真实 PG，curl）**：管理员首登改密→POST /api/apps 注册 inventory 201→DB 核对 app_inventory schema=1/NOLOGIN 角色=1/authenticator 成员资格=1→审计 app.create ok×1→SIGTERM 优雅退出 ✅。
- 测试环境备忘：modeling 测试 setup 清理历史 app_% schema/role（DROP SCHEMA CASCADE→DROP OWNED CASCADE→DROP ROLE），保证可重复运行。
- commit：f6ddcc6、6965438、aa6c692

### B11 / T015+T016（2026-12-31）✅
- **契约修订⑫（解决内部矛盾，使 US2 可达）**：原 rest-api.md 数据 token 要求"应用须已上架"、platform-schema.sql pre_config 仅暴露 published schema，与 US2"开发期（draft）本地预览 CRUD/数据工具可用"矛盾。修订：①迁移 0002 将 pre_config 改为暴露全部已注册应用 schema；②数据 token 门禁改为 published 全员、draft/unpublished 仅 owner/admin（他人 NOT_FOUND，复用 apps.Get 可见性）。安全结果不变：暴露≠授权——匿名被拒（未配 db-anon-role）+role JWT 签名校验+签发门禁+GRANT 硬隔离。两份契约文件已加修订注记。
- 交付：internal/datatoken/token.go（POST /api/apps/{slug}/token → {token,expires_in:3600}）；internal/mcpserver/tools_schema.go（create_table/add_column/list_tables/describe_table，门禁 RequireManage，nullable 默认 create=false/add=true）；tools_data.go（query/insert/update/delete_records：结构化 filter eq/neq/gt/gte/lt/lte/like/in/is 渲染 PostgREST 水平过滤、列名正则拒注入、limit≤100 默认 20、update/delete 强制非空 filter、内部 PostgREST 通道=数据 token+Accept/Content-Profile+Prefer return=representation，与前端 /rest 同路径语义）；internal/testutil/postgrest.go（测试夹具：自起 offline/postgrest 真实子进程，authenticator 免密 trust、db-pre-config、随机空闲端口、随测试清理）；main.go 接线 RegisterSchemaTools/RegisterDataTools/datatoken.RegisterREST。
- **产品级修复**：PostgREST schema 缓存经 NOTIFY 异步重载，建表后立即写数存在 PGRST205 竞态窗口（真实 Agent 序列同样踩中）——pgrstCall 对 404+PGRST205 做 200ms×15 次退避重试，其余错误不重试。
- 验证：`go test ./internal/mcpserver -run 'TestSchemaTools|TestDataTools'` ✅（schema：自动 id/created_at、rest_example、重复 CONFLICT、非法类型 VALIDATION、增列默认 nullable、列表/描述、他人 FORBIDDEN_APP/不存在 NOT_FOUND、审计×2；data：真实 PostgREST 插入/过滤/投影/in/limit 上限/注入列名拒绝/更新/删除/空 filter 拒绝/他人 FORBIDDEN_APP/跨应用 token+他人 Profile 401/匿名 401）；`go test ./internal/datatoken -run TestIsolation` ✅（未认证 401、owner draft 200+claims role/app_id、他人 draft 404、admin 200、published 全员 200、真实 PostgREST 本应用 200/过期 401/篡改 401）；store 旧测试随修订更新（迁移数 2、pre_config 全暴露、清子表满足外键）；全量回归（-p 1）10 包 ✅；build/vet/gofmt ✅。
- **端到端（真实二进制 18092+真实 PostgREST 13000+真实 PG，curl）14/14 ✅**：admin 首登改密→建号 dev1/dev2（initial_password 字段）→注册 e2e-inv 201→owner 换发 draft token 3600/他人 404/admin 200/未认证 401→引擎建表 orders→/rest GET（draft 开发期可达）/POST 201/过滤 qty>=150 返回 1/PATCH 1 行/DELETE 1 行→匿名 401→dev2 应用 token+他人 Profile 403→篡改 token 401。
- 测试踩坑备忘：①登录限速按 IP 5 次/分钟，E2E 复用 change-password 后仍有效的原 token 避免重登；②建号字段为 initial_password（非 password）；③json.Unmarshal 复用旧 map 切片会合并键，断言须用新变量；④go run 模块外文件不能 import internal，辅助程序须放模块内临时目录。
- commit：a2546bd（契约修订+迁移0002+store测试）、6fdf325（datatoken+testutil+main接线）、bf98727（schema/data工具）、6598578（集成测试）

### B12 / T017（2026-12-31）✅
- **设计决策⑬（一人一 key = 签发即轮换）**：store.IssueAPIKey 同事务吊销该用户全部有效旧 key 再插新 key；POST /api/keys 与 GET /api/skillpack 均走轮换，避免"已有有效 key 再签发"的 CONFLICT 死锁。接入包每次下载旧 key 立即失效（README 与门户页明示）。key=adk_+64hex（32 字节 crypto/rand），库存 SHA-256，明文仅签发响应/接入包内出现一次。
- 交付：skill/{SKILL.md,conventions.md,mcp-config.json.tmpl}（Agent 工作流+工具速查+错误码处置表+硬约束；OpenCode remote MCP 配置 {{MCP_URL}}/{{API_KEY}} 占位）；根 embed.go（SkillFS+TemplateFS，模板仅嵌源码/配置，排除 node_modules/dist/lockfile）；internal/store/keys.go（IssueAPIKey/UserIDByKeyHash〔JOIN users 过滤 disabled，吊销/禁用即时〕/ListKeysByUser/KeyByID/RevokeAPIKey 幂等）；internal/auth/apikey.go（GenerateAPIKey/HashAPIKey/KeyStore 接口/KeyAuth 实现 mcpserver.KeyAuthenticator）；internal/auth/keys_handlers.go（GET/POST /api/keys、DELETE /api/keys/{id} 本人/admin 越权 FORBIDDEN+审计、GET /api/skillpack 内存 zip：SKILL/conventions/渲染后 mcp-config〔scheme://r.Host/mcp〕/README/template/*）；audit 补 key.create/key.revoke/skillpack.download；main.go 以 auth.KeyAuth{Keys:st} 替换 nil 鉴权并注册 NewKeyHandlers。
- **模板修正**：template/app/vite.config.ts 增 copy-app-json 插件（apply:'build'，closeBundle 拷 app.json→dist，满足 zip 根含 app.json 发布契约）+ dev 代理补 /api（本地换发数据 token）。模板 npm run check 复验通过，dist 含 app.json。
- 前端：pages/Keys.tsx（接入包下载/生成 key 明文一次性展示+复制/吊销）+ api.ts 扩展（listKeys/createKey/revokeKey/downloadSkillpack blob 下载）+ App.tsx /keys 路由与导航；Keys.test.tsx 3 用例。
- 验证：`go test ./internal/auth -run 'TestAPIKey|TestSkillpack' -v` ✅ 2/2（key 格式/唯一性、签发 201 明文仅一次、列表无明文、真实 MCP HTTP 握手+create_app 身份映射 owner、轮换旧 key 拒/新 key 通、一人一有效 key、他人吊销 403/admin 吊销他人 200/不存在 404、禁用用户 key 即时拒、审计 create×4/revoke×2/denied×1；skillpack zip 10 类文件完整、mcp-config 渲染新 key+URL、新 key 可用旧 key 失效、未认证 401）；门户 `npm run check` ✅（tsc+vitest 13/13〔新增 Keys 3〕+build）；模板 `npm run check` ✅；全量 Go 回归（-p 1）10 包 ✅；build/vet/gofmt ✅。
- **端到端（真实二进制 18092+真实 PG，curl+unzip）15/15 ✅**：admin 首登改密→建号 e2edev→登录改密→签发 key1→key1 MCP create_app（b12-app 归属 e2edev）→GET /api/apps 含本人 draft→skillpack 200 zip 完整→包内新 key≠key1 且 URL 渲染→旧 key 401→新 key tools/list 200→一人一有效 key→吊销即时 401→未认证 MCP 401；审计核对 key.create×2（手工+轮换）/key.revoke×1/skillpack.download×1/app.create×1。
- 测试踩坑备忘：①"我的应用"无独立 /api/apps/mine REST 路由（GET /api/apps 已含本人 draft），E2E 断言用后者；②JSX 路由插入须保持 element={...} 闭合（tsc 即报 TS1109）。
- commit：834f40a（Skill源+embed+key存储/鉴权核心）、0190986（handlers+审计+main接线+模板vite）、7b5ea8c（集成测试）、a6da9de（门户前端）

### B13 / T018（2026-12-31）✅ —— US2 Checkpoint 达成
- 交付：template/app/src/lib/platform.ts 完整版 SDK——**修正骨架缺陷：Accept/Content-Profile 由裸 slug 改为 app_<slug>**（与 PostgREST schema 名一致，骨架版直连必 404）；结构化 Filter（eq/neq/gt/gte/lt/lte/like/in/is，与 MCP data 组同语义）→ buildQuery 渲染 PostgREST 水平过滤（列名正则拒注入、值 URL 编码、in 数组引号转义、is 仅 null/true/false）；from(table).select/insert/update/delete 全 CRUD（update/delete 客户端强制非空 filter，与平台同约束；表名正则校验）；PlatformError 统一解析 PostgREST {code,message}；initPlatform 支持门户重复推送刷新 token + getSession/resetPlatform；fetchDevToken（门户 JWT 经 /api 代理换发数据 token）。
- 示例页：App.tsx 改为 todos CRUD 演示（列表/添加/勾选完成/删除/错误提示；dev 模式 localStorage 键 appdock_dev_token 放门户 JWT 自动换发；生产走 iframe postMessage）；app.json tables=["todos"]、version 0.2.0；vite.config.ts 代理目标支持 APPDOCK_PLATFORM_URL env 覆盖（与 conventions 文档对齐）。
- 验证：模板 `npm run check` ✅（tsc + vitest 14/14〔SDK 10：filter 渲染/编码/in/is/非法列名与值形态/未初始化/Profile 头/204/错误解析/Prefer/空 filter 拒绝/iframe 握手与刷新/dev 换发；页面 4：dev 渲染/添加/PATCH+DELETE/错误 message〕+ build）；全量 Go 回归（-p 1）10 包 ✅（embed 模板更新后重建二进制）；vet/gofmt ✅。
- **端到端（真实二进制 18092+真实 PostgREST 13000+真实 vite dev 5174）17/17 ✅**：admin 首登改密→建号全新账号 e2edev→登录改密→下载接入包（含 T018 新 SDK 与 key）→key MCP create_app demo-app→create_table todos（title text/done bool default false）→REST 换发数据 token→vite dev 就绪（base=/apps/demo-app/）→经 vite 代理 POST 201 落库/GET done=eq.false 过滤/PATCH done=true/DELETE 返回删除行/删后表空/匿名 401→CORS 预检放行 Origin 5174（APPDOCK_CORS_ORIGINS）。
- **US2 Checkpoint（Independent Test）达成**：全新账号下载接入包→Agent（脚本 MCP 客户端模拟，T009 豁免）连接→建应用建表→基于模板页面→本地预览 CRUD 全链路打通。对应 US2 全场景、SC-001 前半程。
- 测试踩坑备忘：①模板 vite base=/apps/<slug>/，根路径 / 返回 302，就绪探测须打 base 路径；②骨架版 SDK Profile 头缺 app_ 前缀属隐性缺陷，单测断言随修正更新。
- commit：3c8020d（SDK+10用例）、fc16cc5（示例页+4用例+app.json+vite env）

### B14 / T019+T020（2026-12-31）✅
- 交付（T019 上传通道）：internal/store/uploads.go（UploadSession CRUD + **ClaimUploadSession 原子核销**：UPDATE … WHERE token_hash 匹配 AND used_at IS NULL AND expires_at>now() RETURNING，一次性/并发重放安全；ListTableNames 读 app_tables 镜像供 tables 归属校验）；internal/publish/upload.go（Service：CreateUpload 门禁 RequireManage〔owner/admin〕+ size 1..52428800 + 15min TTL + token=32字节 crypto/rand hex 库存 SHA-256 + curl_example；PUT /api/uploads/{id}/raw?token= 公开路由〔一次性 token 鉴权〕，声明 size_bytes 即 MaxBytesReader 上限防超量写盘，核销失败分类 404/401/409/410；POST /api/uploads 会话鉴权 multipart(file+app)，暂存 dataDir/uploads/<id>.zip，release 未挂接时 503 UNAVAILABLE〔T021 挂接后同步发布〕；SetReleaser 钩子 + ReleaseResult 出参类型）；internal/mcpserver/tools_publish.go（create_upload 工具，RegisterPublishTools）；config 新增 APPDOCK_PUBLIC_URL（可选，http(s) 校验）；audit 新增 upload.create；main 接线 pubSvc。
- 交付（T020 发布校验）：internal/publish/validate.go——ValidateZip(zipPath, app, ownedTables)：文件 ≤50MB→PAYLOAD_TOO_LARGE；zip 条目安全（绝对路径/盘符/.. 穿越/软链/非常规→ZIP_UNSAFE_ENTRY）；app.json 缺失/非法 JSON/超 1MB→MANIFEST_INVALID；name≠slug→MANIFEST_APP_MISMATCH；displayName 1–40、semver 正则、entry 默认 index.html 且须 .html 并在包内（否则 ENTRY_MISSING）、description≤200、icon svg/png≤100KB 且在包内；tables⊆本应用已建表（否则 TABLE_NOT_OWNED 列出越权表名）。错误统一 *apps.Error，两通道共用（FR-008）。
- **契约偏差记录⑮（upload_url 绝对化）**：MCP 工具 handler 无 HTTP Host 上下文，无法无条件返回绝对 URL。实现：配置 APPDOCK_PUBLIC_URL 时 upload_url/curl_example 为绝对 URL（推荐部署配置）；未配置时为相对路径（以平台地址为基，curl_example 同相对路径，Agent 按 mcp-config 的 url 基址拼接）。语义与契约"可直接 PUT"一致，绝对化依赖部署配置；install.sh（T029）将默认写入该 env。
- 验证：`go test ./internal/publish -run 'TestUpload|TestValidate' -v` ✅（TestUpload 集成：会话出参/15min/门禁 VALIDATION/PAYLOAD_TOO_LARGE/FORBIDDEN_APP/NOT_FOUND/admin 代传、raw 直传 200+暂存字节一致、复用 409/错 token 401/缺 token 401/未知 404/过期 410/超声明 413、multipart 匿名 401/他人 403/缺 file 400/未挂 release 503+暂存落盘；TestValidate 16 非法用例逐码断言+合法最小/全字段包+超 50MB 随机数据包+缺文件，SC-007 全覆盖）；全量 Go 回归（-p 1）11 包 ✅（store TestPreConfig 清场补 upload_sessions 外键依赖）；build/vet/gofmt ✅。
- **端到端（真实二进制 18092+真实 PG+APPDOCK_PUBLIC_URL）19/19 ✅**：health→admin 首登改密→建号 pubdev→登录改密→签发 key→MCP create_app e2e-pub→create_table todos→python zipfile 造合法包（app.json tables=["todos"]+index.html）→create_upload 绝对 URL/15min/curl_example→curl PUT 直传 200 received+字节一致→复用 409→错 token 401→size=0 VALIDATION→52428801 PAYLOAD_TOO_LARGE→第二成员 key create_upload 他人应用 FORBIDDEN_APP→multipart 503 UNAVAILABLE（暂存成功，release 待 T021）→multipart 匿名 401。登录共 3 次（限速内）。
- 测试踩坑备忘：①store.CreateUser 返回 store.User（取 .ID）；②web.NewRouter 需非 nil Config（PostgRESTURL 反代装配）；③新建用户 must_change_password 默认 TRUE，受保护路由测试须先清位；④共享 PG 下 store TestPreConfig 事务清 apps 前须先清 upload_sessions（新外键）。
- commit：e963dc2（T019 核心：store/publish/mcp/config/audit/main）、36dae25（T020 校验+全部测试+store 清场修正）

### B15 / T021（2026-12-31）✅
- 交付：internal/store/versions.go（AppVersion/NextVersion〔MAX+1，调用方持锁〕/PublishVersion〔INSERT app_versions + UPDATE apps.current_version/status 同事务，原子提交点〕/ListVersions 新→旧/VersionByNumber/SetAppCurrent〔T026 回滚用〕）；internal/publish/release.go——Release：每应用 sync.Mutex 互斥（appLocks）→ ListTableNames+ValidateZip → 临时目录解压（与 versions 同文件系统）→ 原子 rename versions/<n> → 预置相对目标软链 → PublishVersion 同事务 → 软链原子 rename 覆盖 current → NOTIFY pgrst（best-effort）→ 审计 app.publish；**任一步失败 current 不变**（DB 失败回收软链预置+版本目录；软链切换失败明示人工介入）；extractZip 500MB 解压总量护栏（zip bomb 加固，契约未列）+ 条目安全兜底；Publish（MCP publish_app：RequireManage + 会话归属 + 暂存文件存在性→Release channel=mcp）；Versions/handleVersions（GET /api/apps/{slug}/versions，owner/admin）；**暂存包无论成败均消费**（defer os.Remove，upload_id 严格一次性，防失败包磁盘残留——E2E 暴露后修正）。
- 挂接：Service 增 locks 字段；RegisterREST 增 versions 路由；main.go pubSvc.SetReleaser(pubSvc.Release)（multipart 同步发布生效）；MCP publish 组扩 publish_app/list_versions（rollback_app 留 T026）。
- 验证：`go test ./internal/publish -run TestRelease -v` ✅（v1 落位出参/文件/软链/apps published+current/暂存消费；v2 切换旧版保留；非法包 MANIFEST_APP_MISMATCH+current 不变+无新版本行+暂存亦消费；并发×2 串行版本号 3/4 不冲突 current=4；publish_app 成功/重复 NOT_FOUND/未知 NOT_FOUND/他人 FORBIDDEN_APP；Versions is_current/排序+REST 200/他人 403/匿名 401；multipart 挂接后 201 v6+channel=web+current 切换）；全量 Go 回归（-p 1）11 包 ✅；build/vet/gofmt ✅。
- **端到端（真实二进制 18092+真实 PG+独立 DATA_DIR）20/20 ✅**：health→admin 首登改密→建号 pubdev→登录改密→key→create_app e2e-rel→create_table todos→zip v1 upload+PUT+publish_app {version:1,url:/apps/e2e-rel/}→versions/1 落位+current→versions/1→list_versions is_current→REST versions 200/匿名 401→v2 发布 current→2 且 v1 保留→非法包（name 不匹配）publish_app MANIFEST_APP_MISMATCH 且 current 不变→重复 publish NOT_FOUND→multipart v3 同步 201+channel=web+current→3→GET /api/apps published/current=3→暂存包零残留。
- **测试环境缺陷修复（清场标识符引号）**：tmpe2e 与 publish 测试清场 `DROP SCHEMA %s` 未加引号，含连字符 slug（app_e2e-rel）语法错误被静默吞掉→残留旧表致 create_table CONFLICT 连锁失败；统一改 `DROP SCHEMA "%s" CASCADE`/`DROP ROLE IF EXISTS "%s"` 后复跑全绿。tmpe2e 增 DROP 错误打印便于诊断。
- commit：6392db1（T021 核心：store/release/mcp/main）、7a73e9f（TestRelease+upload 挂接+清场引号修正）

### B16 / T022+T023（2026-12-31）✅ —— US3 Checkpoint 达成
- 交付（T022 静态托管）：internal/web/appstatic.go——appStatic(dataDir) 托管 `/apps/<slug>/*`：slug 正则校验（与 apps 包一致）→ 无尾斜杠 301 补斜杠 → 根路径读版本目录 app.json 的 entry（默认 index.html，非法/缺失回退）→ 路径穿越显式拒绝（`..`/反斜杠/NUL，ServeMux 清洗后再兜底）→ os.Stat 目录不列目录 → **EvalSymlinks 软链逃逸兜底**（真实路径须在版本目录内）→ 缓存策略（`assets/` 指纹资源 `public, max-age=31536000, immutable`；其余含 HTML `no-cache`）→ http.ServeContent（Content-Type/Range/ModTime）。**每次请求解析 current 软链，发布/回滚即时生效无需重启**。router.go NewRouter 挂载 `GET /apps/`（HEAD 自动匹配）。
- 交付（T023 门户发布页）：api.ts 增 AppSummary/AppVersion/PublishResult 类型 + listApps/getApp/listVersions/uploadApp（multipart FormData，仅带 Authorization 头由浏览器设 boundary，401 统一跳登录，错误统一 ApiError）；pages/AppUpload.tsx（目标应用下拉=本人+admin 全部〔与 RequireManage 一致〕、拖拽区 onDrop/选择文件、客户端预检 .zip/≤50MB/非空、发布成功展示版本+访问地址链接+时间、失败展示 [code] message）；pages/AppVersions.tsx（应用下拉+版本表：版本/语义版本/通道〔Agent MCP/网页〕/时间/当前标记，回滚按钮留 T026）；App.tsx 路由 `/publish` `/versions` + 导航（**避开后端 /apps/ 静态挂载**）。
- 验证：`go test ./internal/web -run TestAppStatic -v` ✅ 3/3（TestAppStatic 根路径 v1+no-cache+text/html/301 补斜杠/assets immutable/缺失/未知/非法 slug/目录列举 404；TestAppStaticSwitch 切 v2 自定义入口 main.html 即时生效+v1 资源隔离 404+无 current 404；TestAppStaticTraversal 编码穿越经 mux 不泄露+直连 handler 原始 .. 400+软链逃逸 404）；门户 `npm run check` ✅（tsc+vitest 20/20〔新增 Publish 7：成员仅见本人/admin 全见/非 zip 拒/超 50MB 拒/发布成功展示版本与地址/后端 422 错误码/版本表当前标记〕+build）；全量 Go 回归（-p 1）11 包 ✅；build/vet/gofmt ✅。
- **端到端（真实二进制 18092+真实 PG+真实 PostgREST 13000+独立 DATA_DIR）28/28 ✅**：health→admin 首登改密→建号 b16dev→登录改密→key→MCP create_app e2e-static+create_table→MCP publish v1→**静态根路径匿名返回 v1 入口+HTML no-cache+text/html**→无尾斜杠 301→assets immutable→缺失/未知/目录 404×3→原始 .. 与编码 %2e%2e 穿越均不泄露 secret→MCP publish v2→**静态即时切换 v2 无需重启**→REST create_app e2e-web+create_table→**multipart 同步发布 201 v1→双通道同包内容一致（web 与 MCP 同 HTML）**→versions channel=web→网页非法包 422 MANIFEST_APP_MISMATCH 且 current 不变→SPA 回退 /publish /versions→门户 bundle 含发布页/版本页→暂存包零残留。登录共 3 次（限速内）。
- **US3 Checkpoint（Independent Test）达成**：同一 zip 分别经 MCP/网页发布→门户均可打开且行为一致；五类非法包全部被拒并明示原因（TestValidate 16 用例+网页通道 422 实证）。对应 US3 全场景、SC-002/007。
- 测试踩坑备忘：①前端交互测试须先 `findByRole("option")` 等下拉异步加载再 fireEvent.change，否则 select 值落空致按钮 disabled；②页面标题与导航链接同名（如"版本历史"）须用 findByLabelText/getByRole 精确定位避免 multiple elements；③静态托管单测无需 DB，t.TempDir 构造 versions+current 软链即可。
- commit：c996b4c（T022：appstatic.go/appstatic_test.go/router.go）、dfa2c58（T023：api.ts/App.tsx/AppUpload/AppVersions/Publish.test）

### B17 / T024（2026-12-31）✅
- 交付（后端元信息扩展，**偏差⑱**）：US4 要求列表展示负责人名，而 appView 原仅 owner_id。store/users.go 增 `UsernamesByIDs(ctx, ids)`（SELECT id,username WHERE id=ANY($1)）；apps/service.go 增 `OwnerNames` 委托；apps/handlers.go `appView(a, ownerName)` 出参增 `owner_name`，`ownerNames` 尽力查询（失败降级空 map 不阻断业务），handleCreate/handleList/handleGet 三处接线。REST GET/POST /api/apps、GET /api/apps/{slug} 均含 owner_name；MCP 出参未动。service_test.go TestAppREST 增 owner_name=="alice" 断言（创建+列表）。
- 交付（门户主页 Home.tsx 重写）：左侧 aside 搜索框（aria-label="搜索应用"，按名称/标识/描述过滤）+ 应用列表（Link aria-label=`打开 <名称>` → /view/:slug；条目展示名称、vN 或状态标签〔已上架/开发中/已下架〕、slug、描述、负责人）；右侧"应用码头"概览卡（应用计数+开发指引）；空态区分"暂无应用"与"无匹配应用"。
- 交付（应用视图 AppView.tsx 新建 + App.tsx 路由 /view/:slug）：iframe src=`/apps/<slug>/` **不含 token**；握手协议与模板 SDK 对齐——应用 postMessage `{type:"appdock:ready"}`，门户回 `{type:"appdock:token",token,slug,restBase:"/rest"}`（targetOrigin=location.origin）；onMessage 仅接受同源且 source===iframe.contentWindow 的 ready 并重推 tokenRef；数据 token 1h，到期前 300s 换发重推（异常短 TTL 兜底 30s）；token 换发失败展示"数据凭据获取失败：[code] message"；应用详情不可见展示"无法打开应用：[code] message"+返回按钮；头部展示名称/vN/负责人。api.ts 增 AppSummary.owner_name 与 getAppToken。
- 验证：`go test ./internal/apps -run TestApp -v` ✅ 2/2（owner_name 断言）；门户 `npm run check` ✅（tsc+vitest **27/27**〔新增 HomeView 7：列表元信息/搜索过滤/点击进视图 iframe 无 token/ready 握手注入/异源 ready 拒绝/token 失败提示/详情 404 错误态〕+build，产物 index-jrUOacTp.js）；全量 Go 回归（-p 1）11 包 ✅；make build ✅。
- **端到端（真实二进制 18092+真实 PG+真实 PostgREST 13000+独立 DATA_DIR=/tmp/adk_b17_data）21/21 ✅**：health→admin 首登改密→建号 b17dev/b17other→登录改密→key→REST create_app 出参 owner_name=b17dev→create_table→列表/详情元信息（草稿无版本）→**草稿 owner 可换发数据 token、非 owner 视同不存在 404（B11 门禁）**→MCP publish v1→详情 status=published current_version=1→**published 全员可换发**→token claim role=app_e2e-home/app_id/1h TTL→**数据 token 经 /rest 反代真实写入 201+读回一致**→匿名 /rest 401→SPA 回退 /view/e2e-home→bundle 含主页/握手协议/错误态→静态托管回归→暂存零残留。登录共 3 次（限速内）。
- 测试踩坑备忘：①草稿应用非 owner 换发数据 token 返回 **404**（视同不存在，不泄露存在性）而非 403，E2E 断言按此；②jsdom 握手测试中初始 token 推送与 spy 安装存在竞态——异源拒绝用例改用受控 Promise 延迟 token 响应，先断言"未推送"再放行 token，时序确定；③vitest 严格 TS 下 mock fetch 未用的 init 参数须删除（TS6133）。
- commit：6f19a73（后端：users.go/service.go/handlers.go/service_test.go）、a7d6e22（前端：api.ts/Home.tsx/AppView.tsx/App.tsx/HomeView.test.tsx）

### B18 / T025（2026-12-31）✅ —— US4 Checkpoint 达成
- 交付：scripts/e2e.sh 由冒烟版升级为**完整业务闭环**（make e2e 入口，31 断言）：构建→tmpe2e 清场→自起 PostgREST（随机空闲端口 13100–13130，生成 conf：authenticator 免密 URI 由 DSN 派生、db-schemas=platform_empty、db-pre-config、jwt-secret 与 appdock 共享）+appdock（独立 mktemp DATA_DIR、APPDOCK_PUBLIC_URL 绝对化）→就绪探测→/mcp 未认证 401→admin 首登改密+建号 e2edev1/e2edev2+登录改密+双 key（登录共 3 次限速内）→双用户各建应用（e2e-loop-a/b）各建同名表 todos→MCP create_upload+PUT+publish_app A v1→静态匿名可达→**dev2 门户列表元信息断言（published A 负责人 dev1/current=1 + 本人 draft B，owner_name）**→MCP 数据 CRUD A（insert×2/query 过滤/update/delete）→**跨应用拒绝：dev2 MCP 查 A 数据 FORBIDDEN_APP；A 数据 token+Accept-Profile B → 403 GRANT 硬隔离**→dev2 换发 published A token 经 /rest 读 A 仅 a1、B token 读 B 仅 b1（**两应用各自录数互不可见**）→匿名 /rest 401→网页 multipart 发布 B 201+channel=web+静态可达→SPA 回退 / /view /publish /versions→bundle 含主页与握手协议→暂存零残留→SIGTERM 优雅退出 exit 0。trap 清理双进程与临时目录。
- **tmpe2e/truncate.go 入库**：原为本地辅助，scripts/e2e.sh 依赖 `go run ./tmpe2e` 清场（TRUNCATE users/audit_logs/upload_sessions + DROP 全部 app_% schema/role，标识符加引号），随本任务提交保证脚本可复现。
- **回滚断言占位**：T025 行原列"回滚"，但 rollback 实现属 T026（B19）；脚本文末留占位注释，T026 补入 v1→v2→rollback v1 ≤10s 断言（时序依赖，非遗漏）。
- 验证：`make e2e` ✅ **31/31**；`go vet ./...` ✅；全量 Go 回归（-p 1）11 包 ✅（本批无 Go 代码变更，cached）。
- **US4 Checkpoint（Independent Test）达成**：两个应用各自录数据互不可见（MCP 工具层 FORBIDDEN_APP + 数据 token GRANT 层 403 双重实证）；完整闭环脚本通过。对应 US4 全场景、SC-001/003/006 初验（SC-001 OpenCode 真机部分 T009 豁免，以脚本 MCP 客户端模拟）。
- 测试踩坑备忘：①PostgREST 根路径匿名返回 **401 PGRST302**（未配 db-anon-role 的预期安全行为），就绪探测须接受任意非 000 响应码而非 curl -f；②就绪探测须带重试循环（PostgREST schema cache 加载约 1s，单次探测竞态）；③建模类型白名单为 **bool**（非 boolean），脚本笔误曾致建表失败连锁 10 项 FAIL——单点根因修复后全绿。
- commit：acb510e（scripts/e2e.sh + tmpe2e/truncate.go）

### B19 / T026（2026-12-31）✅ —— US5 Checkpoint 达成
- 交付（后端回滚）：store/versions.go 增 `DeleteVersion`（GC 删记录，RowsAffected=0→ErrNotFound）；publish/release.go 增 `Rollback(ctx,userID,slug,version)`——RequireManage（owner/admin，他人 FORBIDDEN_APP）→ 每应用互斥 → VersionByNumber（不存在/已 GC → NOT_FOUND）→ 目录存在性兜底 → 预置相对目标软链 → SetAppCurrent（仅切 current_version，**status 不变**）→ 软链原子 rename 覆盖 current → 审计 `app.rollback{version,from}`；**与发布同序（DB 先于软链）**，软链失败时磁盘 current 仍指旧版并明示人工介入；幂等（回滚当前版本仍成功）。REST `POST /api/apps/{slug}/rollback`（upload.go RegisterREST 注册，{version} 正整数校验，MaxBytesReader 1KB，出参 {current_version}）。
- 交付（版本 GC）：release.go `gcVersions`——Release 尾部审计后 best-effort 触发；ListVersions 新→旧，保留最近 **10** 版（keepVersions=10），**current 与最新版永不删**；超保留版先 RemoveAll 目录再 DeleteVersion，失败仅 slog 不阻断发布。被 GC 版本回滚 → NOT_FOUND（契约 mcp-tools.md）。
- 交付（MCP）：tools_publish.go 增 `rollback_app {app,version}` → {current_version}（与 REST 同 Service.Rollback；错误经 IsError 结果文本 JSON 载体）。
- 交付（门户）：api.ts 增 `rollbackApp(slug,version)`；AppVersions.tsx 版本表增"操作"列——非当前版本渲染"回滚到 vN"按钮（outline/sm，mutation pending 禁用），成功提示"已回滚到 vN，刷新应用页面即可看到旧版。"并 invalidate versions/apps，失败展示 [code] message（ApiError）；CardDescription 更新为回滚能力说明。
- 交付（E2E）：scripts/e2e.sh 文末 T026 占位替换为**回滚闭环段（10 断言）**：MCP publish A v2→静态 v2 生效→MCP rollback_app→v1→静态恢复 v1（≤10s）→versions is_current=1→他人回滚 FORBIDDEN_APP→不存在版本 NOT_FOUND→REST rollback v2 200 {current_version:2}→静态 v2→回滚段暂存零残留。审计落库断言由 Go 测试覆盖（审计查询 API 属 T027）。
- 验证：`go test ./internal/publish -run 'TestRollback|TestGC' -v` ✅ 2/2——TestRollback（软链/DB/status 不变/幂等/NOT_FOUND/FORBIDDEN_APP/REST 200·403·401·400·404/审计 ok×3+denied≥1）；TestGC（12 连发仅留 3..12、1/2 目录+记录清理、已 GC 回滚 NOT_FOUND、最旧保留版可回滚、current 护栏、v13 后留 4..13）；门户 `npm run check` ✅（tsc+vitest **29/29**〔新增回滚 2：按钮渲染/POST body/成功提示、GC 404 错误态〕+build，产物 index-C2m5q03c.js）；`go vet ./...` ✅；全量 Go 回归（-p 1）11 包 ✅；make build ✅。
- **端到端 `make e2e` ✅ 41/41**（31+回滚段 10）：完整闭环含 US5 回滚实证（真实二进制+真实 PG+真实 PostgREST，静态内容 v1↔v2 秒级切换）。
- **US5 Checkpoint 达成**：v1→v2→回滚 v1 门户（静态托管）行为恢复；审计 app.rollback 落库可查（DB 计数核验；审计页 UI 属 T027/US6）。SC-004（回滚 ≤10s）实证。
- commit：bd0a1cd（后端核心：versions.go/release.go/upload.go）、3562792（tools_publish.go/rollback_test.go/e2e.sh）、2222f9d（前端：api.ts/AppVersions.tsx/Publish.test.tsx）

### B20 / T027（2026-12-31）✅ —— US6 Checkpoint 达成
- 交付（后端状态机）：store/apps.go 增 `SetAppStatus`（RowsAffected=0→ErrNotFound）；apps/service.go 增 `Unpublish`（RequireManage→仅 published 可下架否则 VALIDATION 带当前状态→SetAppStatus→审计 `app.unpublish{from:published}`）与 `Republish`（仅 unpublished 且 CurrentVersion 非 nil，草稿提示"请先发布版本"→审计 `app.republish{version}`）；**数据（schema/表/行）与版本/current 全部不动**，可见性与数据 token 门禁随 status 自动收紧（复用 Get/ListVisible 规则：下架后非 owner/admin 视同不存在）。apps/handlers.go 注册 `POST /api/apps/{slug}/unpublish|publish`（owner/admin，无 body，出参 appView 含 status/owner_name）。
- 交付（审计 REST，**偏差⑳**）：新建 `internal/auth/audit_handlers.go`——`GET /api/audit`（admin）放 **auth 包**而非 audit 包，因 store→audit 单向依赖（audit 包 import store 会成环），复用 auth 的 requireAdmin/writeError/writeJSON 范式；越权拒绝落 `auth.admin_denied`。参数语义：**action 精确匹配、actor=用户名**（UserByUsername 解析，未知用户名返回空结果 total=0 不报错不泄露存在性）、page≥1 否则 400 VALIDATION_FAILED、**page_size 固定 20**（契约仅约定 page）。出参 {items:[{id,actor_id,actor_name,action,object_type,object_id,result,detail,created_at RFC3339}],page,page_size,total}；actor_name 经 UsernamesByIDs 尽力补全（失败降级空）。main.go 接线 `auth.NewAuditHandlers(st, audit.NewRecorder(st)).Register(router)`。
- 交付（门户）：api.ts 增 AuditRecord/AuditPage 类型 + `unpublishApp/republishApp`（POST 无 body）+ `listAudit({action,actor,page})`（URLSearchParams，page 仅 >1 携带）；新建 `pages/Audit.tsx`（admin）——操作类型下拉（18 类动作中文标签+action 值）/操作人用户名输入+筛选按钮/记录表（时间/操作人/操作/对象/结果徽章 成功·拒绝·失败/详情 JSON）/分页（共 N 条·第 X/Y 页，上下页边界禁用）；member 访问展示"审计查询失败（需要管理员权限）"且导航无入口。App.tsx 增 /audit 路由 + admin 条件导航"审计日志"。AppVersions.tsx 选中应用增状态行（已上架/已下架/开发中）+ 下架/重新上架按钮（listing mutation，成功提示数据保留/恢复展示，失败 [code] message）。
- 交付（测试）：新建 internal/apps/unpublish_test.go `TestUnpublish`（publishDirect 存储层直置发布态聚焦状态机；他人 FORBIDDEN_APP/owner 下架/表元数据+版本+current 保留/bob Get NOT_FOUND+列表隐藏/owner+admin 仍可见/重复下架·草稿下架·草稿上架·已上架再上架均 VALIDATION/重新上架全员恢复/admin 下架他人应用/REST 403·401·200 出参·404/审计 member 403·匿名 401·admin 200·action 过滤·actor+action 恰 2 条·ghost 空·page=0 400/审计计数 unpublish ok×3 republish ok×2）；service_test.go 夹具增注册审计路由。门户新建 Audit.test.tsx 5 用例 + Publish.test.tsx 增下架/上架 2 用例（独立 listingFetch mock，不动 baseFetch 既有断言）。
- 交付（E2E）：scripts/e2e.sh 回滚段后、优雅退出前增 **T027 段 11 断言**：owner 下架 200 status=unpublished→他人列表消失→owner 仍可见→版本数据保留→非 owner 换发数据 token 404（门禁收紧）→重新上架 200 published→他人列表恢复→member 审计 403→匿名 401→admin action=app.unpublish&actor=e2edev1 过滤恰 1 条且 actor_name 已解析→page=0 400。
- 验证：`go test ./internal/apps -run TestUnpublish -v` ✅；门户 `npm run check` ✅（tsc+vitest **36/36**〔29+审计 5+下架上架 2〕+build）；gofmt/go vet ✅；全量 Go 回归（-p 1）11 包 ✅；make build ✅。
- **端到端 `make e2e` ✅ 52/52**（41+T027 段 11）：US6 全链路实证（真实二进制+真实 PG+真实 PostgREST）。
- **US6 Checkpoint 达成**：下架→列表消失→数据仍在→重新上架恢复；管理员审计 REST+页面可查登录/建模/发布/回滚/下架五类操作（action 全集 18 类）。FR-010/011 覆盖闭环。
- 实现备忘：actor+action=app.republish 过滤断言为 **2 条**（shop-app 服务层 + rest-app REST 均 alice 操作），初写 1 条已修正；审计 handler 依赖方向约束见偏差⑳。
- commit：1ce09a3（后端核心：store/apps.go、apps/service.go、apps/handlers.go、auth/audit_handlers.go、main.go）、20d8792（service_test.go/unpublish_test.go）、2cb86c4（e2e.sh）、3020225（前端：api.ts/Audit.tsx/App.tsx/AppVersions.tsx）、4914694（Audit.test.tsx/Publish.test.tsx）

### B21 / T028（2026-12-31）✅ —— get_logs + 磁盘水位
- 交付（磁盘水位）：新建 `internal/publish/disk.go`——`DiskWarnPct=90`（告警阈值常量）、`DiskUsagePct(dir)`（syscall.Statfs，(Blocks-Bfree)/Blocks×100；**目录未创建时向上取最近存在祖先**，不可测返回 -1 降级）、`diskWarning(pct,threshold)` 纯函数（低于阈值/不可测返回空）。Service 增私有 `warnPct` 字段（NewService 默认 DiskWarnPct，同包测试可注入强制触发）。Release 尾部：水位超阈值时 **ReleaseResult 增 `disk_warning` 字段（omitempty，契约扩展㉑）明示告警不静默失败** + slog.Warn + 追加一条审计 `app.publish{version,disk_warning}`（发布本身仍成功，current 已切换）。
- 交付（存储）：store/audit.go 增 `ListAppAudit(ctx,slugs,limit)`——object_type='app' AND object_id=ANY(slugs) AND action IN (app.publish/app.rollback/app.unpublish/app.republish)，新→旧 limit 截断；空 slugs 直接返回空（发布失败/校验失败在 T021 起即以 app.publish result=error 落审计，故 publish 日志直接复用审计表，无需新日志表）。
- 交付（MCP debug 组）：新建 `internal/mcpserver/tools_debug.go`——`get_logs {app?,kind,limit?}`：kind=publish 指定 app 走 RequireManage（他人 FORBIDDEN_APP），省略时 member 聚合 ListMine、admin 聚合 ListVisible；审计 result→level 映射 ok→info/denied→warn/error→error，detail 合并 `app` 字段；kind=server 仅 admin（否则 FORBIDDEN），取 **LogRing 环形缓冲**（NewLogRing(500)，mutex 保护，新→旧 Snapshot）；limit 默认 50、>200 或 <0 VALIDATION；kind 非法 VALIDATION。运行日志采集：`RingHandler` 实现 slog.Handler（Handle 时 Push {ts,level,event,detail=attrs} 后透传下游 JSONHandler；WithAttrs/WithGroup 包装保持 ring 共享）。
- 交付（health + main 接线）：web.Deps 增 `DiskUsage func() float64`（**依赖注入避免 web→publish 反向依赖**，publish 已 import web）；handleHealth 出参增 `disk_usage_pct`（保留 1 位小数，不可测/未注入时省略字段不影响存活判定，契约 rest-api.md）。main.go：logRing=NewLogRing(500) + slog.SetDefault(RingHandler(JSONHandler)) + RegisterDebugTools(appSvc,st,logRing) + deps.DiskUsage=DiskUsagePct(cfg.DataDir)。
- 交付（Skill/E2E）：skill/SKILL.md 工作流增第 8 步"排障"（get_logs 速查 + disk_warning 语义）；scripts/e2e.sh T027 段后增 **T028 段 5 断言**：get_logs publish A 含 app.publish+app.rollback 且条目结构符合契约→他人应用 FORBIDDEN_APP→member 查 server FORBIDDEN→非法 kind VALIDATION→health 含 disk_usage_pct∈[0,100)。
- 验证：`go test ./internal/publish ./internal/mcpserver -run 'TestDisk|TestLogs' -v` ✅ 3/3——TestDisk（阈值纯函数 4 例+Statfs 实测+未创建目录祖先回退）；TestDiskWarningOnRelease（warnPct=101 无告警 / warnPct=0 强制触发：发布成功+disk_warning 非空+审计 detail 落库）；TestLogs（进程内 MCP 双连接 member/admin：指定 app 新→旧+级别映射+detail.app、省略 app 仅本人聚合、limit=1 生效、limit=201/非法 kind VALIDATION、他人应用 FORBIDDEN_APP、member server FORBIDDEN、admin server 取环形缓冲新→旧、admin 可查他人应用）。gofmt/go vet ✅；make build ✅；全量 Go 回归（-p 1）11 包 ✅。
- **端到端 `make e2e` ✅ 57/57**（52+T028 段 5）。
- 实现备忘/偏差㉑：①publish 出参增 `disk_warning` 为契约扩展（原契约仅 {version,semver,url,published_at}），按连续执行授权处理并在此注记；②server 日志为**进程内环形缓冲 500 条**（重启即清空，M1 不落盘——持久化日志属运维面 journald 职责）；③RingHandler.WithAttrs 预设 attrs 不进 ring detail（main 仅用根 logger，无实际影响）；④go-sdk jsonschema tag 不允许 `WORD=` 开头片段（"publish=..." 触发 AddTool panic），工具入参描述改用"publish（...）或 server（...）"措辞——**后续新工具 tag 内避免等号赋值式写法**。
- commit：326ade1（disk.go/upload.go/release.go/store/audit.go）、a3a81d8（tools_debug.go/tools_debug_test.go/disk_test.go）、9e5a1c8（router.go/main.go）、e6af39d（e2e.sh/SKILL.md）

### B21 / T029（2026-12-31）✅ —— 离线安装定稿 + npm 快照 + quickstart
- 交付（install.sh 完整重写，deploy/install.sh）：四模式 `--check`（OS/arch/curl/tar/端口/物料预检，缺 offline/pg17/{postgres,initdb,pg_ctl}、offline/postgrest、bin/appdock 即 fail）/ 无参 install（需 root+systemd）/ `--no-service`（当前用户直起进程，PID+日志落 `$PREFIX/run/`，供非 root 演练）/ `--stop`（kill PID + pg_ctl -m fast stop）。env 覆盖：APPDOCK_PREFIX（默认 /opt/appdock）、APPDOCK_PORTS（默认 "8080 3000 5433"）、APPDOCK_PUBLIC_URL（默认 http://<hostname -I 首IP>:平台端口，生产建议内网域名）。流程：layout（cp 二进制+pg17 → bin/pg/etc/run/data）→ gen_config（etc/appdock.env **幂等不重置**：JWT=64hex、初始管理员密码=adk-+24hex、LISTEN=0.0.0.0、DSN=appdock_admin@127.0.0.1:PG端口/postgres、PUBLIC_URL；600 权限；postgrest.conf 由模板 sed 替换 JWT 占位/PG 端口/PostgREST 端口）→ init_db（PG_VERSION 存在跳过；`initdb -U appdock_admin --auth=trust -E UTF8 --locale=C`；install 模式经 `su -s /bin/bash appdock -c` 执行）→ 起服 → summary（打印门户地址+初始管理员密码）。
- 交付（数据库定稿，偏差④落实）：**不另建 appdock 库，直接用 initdb 自带 `postgres` 维护库**（zonky 精简包无 psql/createdb）；平台对象全部在 platform 与 app_% schema 内。postgrest.conf db-uri 改 `postgres://authenticator@127.0.0.1:5433/postgres`（trust 免密，注释明示安全边界：同机本地用户可连库，单机内网可接受）。
- 交付（systemd 顺序修正）：appdock.service 改 `After/Wants=postgresql.service`（原依赖 postgrest 是错的——appdock 迁移先建 authenticator，PostgREST 才能起）；postgrest.service 改 `After/Requires=appdock.service`。install.sh 安装 unit 时统一加 **appdock- 前缀**（appdock-postgresql/appdock/appdock-postgrest，避免与发行版 postgresql.service 冲突；仓库内文件名不变），sed 替换 PREFIX 与 PG 端口；enable 顺序 PG→appdock（wait_health 60s）→postgrest。
- 交付（npm 快照，偏差②落实）：新建 `scripts/make-npm-snapshot.sh`——校验两工程 lockfile+node_modules 存在后 tar（排除 node_modules/.vite），产 `offline/npm-snapshot.tar.gz` + `.sha256`（均不入库）；离线开发机仓库根解压后直接 `npm run build`，零网络。
- 交付（文档）：新建 `docs/quickstart.md`（开发机备包→root 安装→内网域名/端口→安全边界→管理员初始化→OpenCode 开发发布→运维/备份/升级全流程；备份=停服文件级打包 data/+etc/，zonky 无 pg_dump）；`deploy/offline-manifest.md` 更新（npm 快照行、unit 前缀命名、run/ 目录、trust/postgres 维护库说明）。
- 验证（全部通过）：`bash -n` install.sh/make-npm-snapshot.sh ✅；`--check`（APPDOCK_PORTS="18201 13201 5544"）✅；**干净目录完整安装演练**（mktemp 目录 + `--no-service`）✅——initdb/迁移/健康检查一次通过；对已安装实例功能验收 ✅ 9 项：health 含 disk_usage_pct=11.6、admin 首登 must_change=true、改密 200、建号 201、开发者 skillpack 200（zip 22 文件含 SKILL.md+mcp-config）、匿名 /rest 401、匿名 /mcp 401、门户 / 200、PostgREST 直连 401；`--stop` ✅ 端口释放。**npm 快照演练** ✅：生成 tar.gz+sha256（7645080e…）；净室（仅源码+快照解压，无 npm install）`npm run build` 模板与门户均成功（dist/app.json、dist/index.html 产出）。
- 实现备忘/偏差㉒：①**root+systemd 生产路径在开发 VM 无法实测**（非 root、systemd 不可用）——`su -s /bin/bash appdock -c` 与 systemctl 链路仅静态审查，`--no-service` 全链路已实测；首次生产安装建议先 `--check`；②bash `set -e` 下 `[ cond ] && x=1` 条件为假即整脚本退出（install.sh 曾踩，已改 if）；③快照含 node_modules 全量（~390MB 源，tar.gz 后随包交付），排除 .vite 缓存；④重复安装幂等边界：PGDATA/env 不重置，但**服务运行中重复执行会被端口预检拦下**（属预期防呆）。
- commit：e2b54be（deploy/install.sh、deploy/postgrest.conf、deploy/appdock.service、deploy/postgrest.service、scripts/make-npm-snapshot.sh、docs/quickstart.md、deploy/offline-manifest.md）

### B22 / T030（2026-12-31）✅ —— 终验通过 + Converge 完成
- 终验套件（全部实跑通过）：①`go test -p 1 -count=1 ./...` **11 包全绿（强制重跑非缓存）**；②`make e2e` **57/57**；③门户 `npm run check` ✅（tsc+vitest 36/36+build，gzip 143.14KB）+ 模板 `npm run check` ✅（tsc+vitest 14/14+build，gzip 91.72KB）；④**SC-006 性能探针**（真实二进制+独立 DATA_DIR 手工构造 perf-app 版本目录+current 软链）：门户 / 8.8ms、/login 1.7ms、应用静态页 1.2ms、300KB 资源 1.7ms——远小于 2s（回环测量，内网余量充足）。
- 交付：新建 `docs/verification/m1-acceptance.md`——终验命令结果表、**SC-001~007 逐条证据**（SC-001 脚本模拟+T009 豁免、SC-002 秒级生效+双通道一致、SC-003 双层隔离+全路径 401、SC-004 秒级回滚、SC-005 物料本地化零网络安装演练、SC-006 探针数据、SC-007 16 非法用例）、US1–US6 Checkpoint 汇总、**残留项 3 条明示**（OpenCode 真机豁免/root+systemd 生产路径待复核/真实用户指标待上线验证）。
- Converge 回写：spec.md Status→**Implemented**（含残留注记）；plan.md **Actual Deviations** 按 D1–D8 决策逐项回写实际偏差与理由（①–㉒汇总）；tasks.md T030 ✅、批次线 B22 ✅、本记录。
- **M1 结论：通过。** T001–T030 全部完成（T009 用户豁免 ⊘）；FR-001~012 无遗漏；US1–US6 Checkpoint 全达成。
- commit：见本批推送（docs/verification/m1-acceptance.md、spec.md、plan.md、tasks.md）
