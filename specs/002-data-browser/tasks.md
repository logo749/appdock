# Tasks: 数据管理 —— 网页端表数据浏览与单条删除

**Feature**: `002-data-browser` | **Plan**: [plan.md](plan.md) | **Contract**: [contracts/data-api.md](contracts/data-api.md)
**执行协议**：用户已授权连续执行（"继续，不用问我了"）；每批 1–2 个任务，完成即运行验证命令并推送，执行记录回写本文件；OpenCode 真机相关不在本迭代范围。

## 任务清单

### Phase A: Foundational（共享通道重构）

- [x] **T001** [Foundation] 抽取 internal/datax 共享通道
  - 目标文件：新增 `internal/datax/channel.go`、`internal/datax/channel_test.go`；修改 `internal/mcpserver/tools_data.go`（委托 datax，保留薄别名）
  - 前置依赖：无
  - 完成标准：pgrstCall/renderFilter/pgrstError/filterArg/列名正则迁入 datax 并导出；新增 WithCount 选项（Prefer count=exact + Content-Range 解析）；MCP 工具入参/出参/错误文案零变化
  - 验证：`go build ./... && go test -p 1 -count=1 ./internal/datax/ ./internal/mcpserver/`（既有 MCP 测试全绿）

### Phase B: US1 数据浏览（后端）

- [x] **T002** [US1] ~~store.ListAllApps（admin 全量应用清单）~~ **已取消**（B2 发现 store.ListVisibleApps(admin=true) 已返回全量、ListMyApps 返回本人全部状态，无需新增；见执行记录偏差①）
  - 目标文件：`internal/store/apps.go`（+ListAllApps）、`internal/store/apps_test.go`（若存在则追加，否则并入 T003 测试覆盖）
  - 前置依赖：无（可与 T001 并行）
  - 完成标准：返回全部应用（含 draft/unpublished），按创建时间倒序
  - 验证：`go test -p 1 -count=1 ./internal/store/`
- [x] **T003** [US1] dataapi 只读四端点（apps/tables/schema/records）
  - 目标文件：新增 `internal/dataapi/handlers.go`、`internal/dataapi/service.go`、`internal/dataapi/handlers_test.go`
  - 前置依赖：T001、T002
  - 完成标准：契约四端点实现；RequireManage 门禁；limit 枚举/offset/filter 三参数同缺同现/op 与列类型匹配校验；records 固定 id.desc + count=exact；权限矩阵测试（member 403、他人 owner 403、admin 全通、未认证 401）
  - 验证：`go test -p 1 -count=1 ./internal/dataapi/`
- [x] **T004** [US1] main.go 装配 + e2e M2 只读断言组
  - 目标文件：`cmd/appdock/main.go`、`scripts/e2e.sh`
  - 前置依赖：T003
  - 完成标准：dataapi 挂到 Router（svc/engine/issuer/postgrestURL/recorder）；e2e 新增：owner 网页 API 列表/表计数/结构/分页过滤命中、member 直连 403、他人 owner 403；既有 57 断言不回归
  - 验证：`make e2e`

### Phase C: US2 单条删除（后端）

- [x] **T005** [US2] dataapi DELETE + 审计
  - 目标文件：`internal/dataapi/handlers.go`、`internal/dataapi/service.go`、`internal/dataapi/handlers_test.go`
  - 前置依赖：T003
  - 完成标准：主键正整数校验；affected=0→404"记录不存在"；成功/失败均写审计 data.delete（detail 含 id/app/table，失败带 reason）；测试覆盖删除成功、重复删除 404、member 403、审计落库断言
  - 验证：`go test -p 1 -count=1 ./internal/dataapi/`
- [x] **T006** [US2] e2e 删除链路断言
  - 目标文件：`scripts/e2e.sh`
  - 前置依赖：T004、T005
  - 完成标准：e2e 新增：网页删除→affected=1→审计含 data.delete→应用 /rest 查询该行消失（US2.5）→重复删除 404
  - 验证：`make e2e`

### Phase D: US1+US2 前端

- [x] **T007** [P][US1] api.ts 客户端函数与类型
  - 目标文件：`web/portal/src/lib/api.ts`、`web/portal/src/lib/api.test.ts`
  - 前置依赖：契约（可与后端并行）
  - 完成标准：listDataApps/listDataTables/getTableSchema/listRecords/deleteRecord 五函数 + TS 类型；错误解析沿用统一 ApiError；用例覆盖参数拼接与错误分支
  - 验证：`cd web/portal && npx vitest run src/lib/api.test.ts`
- [x] **T008** [US1] Data.tsx 浏览页 + 导航/路由
  - 目标文件：新增 `web/portal/src/pages/Data.tsx`、`web/portal/src/Data.test.tsx`；修改 `web/portal/src/App.tsx`
  - 前置依赖：T007
  - 完成标准：选应用→表清单（含记录数）→列结构+记录分页（20/50/100、翻页保持过滤）+单列过滤（text 包含/其余精确）；长值截断可展开、时间本地化、bool ✓/✗、null 灰字；空态；导航入口 admin 或有可管理应用才显示；member 直连显示无权限空态
  - 验证：`cd web/portal && npx vitest run src/Data.test.tsx && npm run check`
- [x] **T009** [US2] 行内两步删除 + 审计页选项
  - 目标文件：`web/portal/src/pages/Data.tsx`、`web/portal/src/Data.test.tsx`、`web/portal/src/pages/Audit.tsx`、`web/portal/src/Audit.test.tsx`
  - 前置依赖：T008
  - 完成标准：删除→行内"确认删除/取消"两步确认；取消零请求；成功刷新当前页；404 提示"记录不存在"并刷新；Audit action 下拉 +data.delete（"数据删除"）
  - 验证：`cd web/portal && npm run check`

### Phase E: Polish & Converge

- [x] **T010** [Polish] 全量回归 + 文档 + 浏览器演示
  - 目标文件：`docs/quickstart.md`；演示截图（项目目录，不入库）
  - 前置依赖：T001–T009
  - 完成标准：`go test -p 1 -count=1 ./...` 全绿、`make e2e` 全绿（57+M2）、门户与模板 check/build 全绿；quickstart 补数据管理一句；演示环境浏览器走 US1/US2 截图（浏览/过滤/删除/审计）
  - 验证：上述命令实跑 + 截图交付
- [x] **T011** [Polish] Converge 回写
  - 目标文件：`specs/002-data-browser/spec.md`（Status→Implemented）、`plan.md`（Actual Deviations）、`tasks.md`（全勾选+执行记录）
  - 前置依赖：T010
  - 完成标准：三文档与实现一致并推送，字节校验
  - 验证：git hash-object vs 远端 blob / raw cmp

## 覆盖矩阵（FR → 任务）

| FR | 任务 | SC | 验证 |
|---|---|---|---|
| FR-001 入口与鉴权 | T003/T008 | SC-002 | T003 权限矩阵 + T004 e2e 403 |
| FR-002 表清单+记录数 | T003 | SC-001 | T003/T004 |
| FR-003 列结构 | T003 | SC-001 | T003/T004 |
| FR-004 分页浏览 | T003/T008 | SC-004 | T003 + T008 交互测试 |
| FR-005 单列过滤 | T003/T008 | SC-001/004 | T003/T004/T008 |
| FR-006 单条删除+二次确认 | T005/T009 | SC-003 | T005/T006/T009 |
| FR-007 删除审计 | T005/T009 | SC-003 | T005 落库断言 + T006 e2e |
| （回归）M1 不回归 | T001/T004/T010 | SC-005 | 既有测试 + e2e 57 断言 |

无孤儿任务；每批执行后在下方追加执行记录。

## 执行记录

### B1（T001）datax 抽取 — 完成
- 变更：新增 internal/datax/channel.go（导出 Call/RenderFilter/PgrstError/Filter/ColRe，新增 WithCount：Prefer 追加 count=exact + Content-Range 解析 total，无头时 -1）；mcpserver/tools_data.go 改薄别名委托（MCP 不启用 WithCount，行为零变化）；channel_test.go 覆盖过滤渲染/头契约/count/PGRST205 退避重试。
- 验证：go build ./... && go vet ./... && go test -p 1 -count=1 ./internal/datax/ ./internal/mcpserver/ 全绿。
- 推送：5843302（channel.go+tools_data.go）、4e7f5f5（channel_test.go 补推）；raw cmp 三文件字节一致。

### B2（T003+T005，T002 取消）dataapi 五端点 — 完成
- 变更：新增 internal/dataapi/{service.go,handlers.go,handlers_test.go}；五端点挂 rt.API（会话鉴权）+RequireManage（owner/admin）；records 固定 id.desc、limit 枚举 20/50/100、filter 三参数同缺同现、like 仅 text 渲染 *value*、eq 按列类型校验（bool/int/bigint/numeric，jsonb 拒绝）；DELETE 仅正整数主键，affected=0→404"记录不存在"；成功/失败/越权均写审计 data.delete（audit.go +ActionDataDelete）。
- **偏差①（T002 取消）**：store.ListVisibleApps(ctx,uid,isAdmin=true) 已返回全量（ORDER BY id），ListMyApps 返回本人全部状态含 draft/unpublished；dataapi 直接复用，未新增 store.ListAllApps。
- **偏差②（plan 未预见）**：PostgREST count=exact 返回 206 Partial Content 而非 200；Tables/Records 状态判断接受 200/206。
- 验证：go test -p 1 -count=1 ./internal/dataapi/ ./internal/mcpserver/ ./internal/datax/ ./internal/store/ ./internal/apps/ ./internal/auth/ 全绿（含权限矩阵：member 403/他人 owner 403/admin 全通/匿名 401；删除成功/重复 404/审计落库）。
- 推送：2076514（service+handlers）、75ad485（test+audit）；raw cmp 四文件字节一致。

### B3（T004+T006）装配 + e2e M2 断言组 — 完成
- 变更：cmd/appdock/main.go 装配 dataapi.RegisterREST（appSvc/eng/issuer/recorder/PostgRESTURL，eng 提升至 if st!=nil 块）；scripts/e2e.sh 追加 M2 断言组 19 条（apps 可见性 owner/admin、tables 计数、403/401 门禁、schema 自动列、records 默认序+total、like/bool-eq 过滤、limit 非枚举 400、admin 浏览、SPA /data 回退、插入待删行、他人删除 403、owner 删除 affected=1、重复删除 404、/rest 该行消失 US2.5、审计 data.delete ok+error 各 1、删除后计数回 1）。
- 验证：make e2e **PASS=76 FAIL=0**（M1 基线 57 + M2 19，零回归）；bash -n 语法通过。
- 推送：9144c24（main.go）、28ff960（e2e.sh；首次 a4ed33b 内容与磁盘漂移，已按磁盘真实版本重推覆盖）；main.go raw cmp 一致，e2e.sh 补末尾换行后 git hash-object=6a6c6833 与远端 blob 一致。

### B4（T007）api.ts 客户端 — 完成
- 变更：lib/api.ts 新增 DataApp/DataTable/DataColumn/RecordPage/RecordFilter 类型与 listDataApps/listDataTables/getTableSchema/listRecords/deleteRecord 五函数（沿用统一 request/ApiError/401 跳登录）；api.test.ts 新增 4 用例（路径出参、参数拼接与 form 编码、DELETE/404、403/401）。
- 验证：npx vitest run src/lib/api.test.ts **8/8 全绿**。测试修正一处：URLSearchParams 空格编码为 +（form 编码），Go Query() 解码一致，断言改用 URLSearchParams 基准。
- 推送：ed8acc6；补末尾换行后 raw cmp 两文件字节一致。

### B5（T008+T009）Data 页 + 导航 + 审计选项 — 完成
- 变更：新增 pages/Data.tsx（选应用→表清单含记录数→列结构+分页 20/50/100+单列过滤 like 仅 text；长值 >40 字符截断展开/收起、时间本地化、bool ✓/✗、null 灰字；行内两步删除，成功/404 均刷新 records+tables；空态/无权限态）；App.tsx +/data 路由与条件导航（admin 或有可管理应用，共享 data-apps 缓存键）；Audit.tsx action 下拉 +data.delete（数据删除）；新增 Data.test.tsx 8 用例、Audit.test.tsx +1 用例。
- 验证：npm run check **49/49 全绿 + vite build 成功**。测试修正两处：过滤/翻页后需 findBy* 等待重渲染（react-query 新键 isLoading 期间控件卸载）；长标题样本需真实 >40 字符。
- 推送：80357f4（Data.tsx）、2aba5e2（Data.test.tsx）、5b67d47（App/Audit/Audit.test）；五文件补末尾换行后 raw cmp 字节一致。dist 资产按 .gitignore 不入库（构建时 npm build→go build 嵌入）。

### T010 全量回归 + 文档 + 浏览器演示 — 完成
- 验证：go vet ./... 通过；go test -p 1 -count=1 ./... **13 包全绿**；make e2e **PASS=76 FAIL=0**（二次复跑零回归）；门户 npm run check 49/49+build；模板 npm run check **14/14+build**。
- 文档：docs/quickstart.md 补「数据管理（M2）」运维条目，审计类型 18→19；推送 a6b1080，raw cmp 一致。
- 演示：make build 重建 M2 二进制，.demo/seed.sh 重置演示环境（18300）；内置浏览器以 devli 走浏览→like 过滤命中 1 条→两步删除 #3→计数 3→2，admin 审计过滤 data.delete 恰 1 条（detail 含 id/app/table）；截图 10–14 固化 demo-screenshots/（不入库）。

### T011 Converge — 完成
- spec.md Status→Implemented；plan.md Actual Deviations 回写偏差①（T002 取消复用查询）②（count=exact 206）③（零新依赖）；tasks.md 全勾选+执行记录 B1–B5/T010/T011。三文档推送并字节校验。
