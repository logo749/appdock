# Tasks: 数据管理 —— 网页端表数据浏览与单条删除

**Feature**: `002-data-browser` | **Plan**: [plan.md](plan.md) | **Contract**: [contracts/data-api.md](contracts/data-api.md)
**执行协议**：用户已授权连续执行（"继续，不用问我了"）；每批 1–2 个任务，完成即运行验证命令并推送，执行记录回写本文件；OpenCode 真机相关不在本迭代范围。

## 任务清单

### Phase A: Foundational（共享通道重构）

- [ ] **T001** [Foundation] 抽取 internal/datax 共享通道
  - 目标文件：新增 `internal/datax/channel.go`、`internal/datax/channel_test.go`；修改 `internal/mcpserver/tools_data.go`（委托 datax，保留薄别名）
  - 前置依赖：无
  - 完成标准：pgrstCall/renderFilter/pgrstError/filterArg/列名正则迁入 datax 并导出；新增 WithCount 选项（Prefer count=exact + Content-Range 解析）；MCP 工具入参/出参/错误文案零变化
  - 验证：`go build ./... && go test -p 1 -count=1 ./internal/datax/ ./internal/mcpserver/`（既有 MCP 测试全绿）

### Phase B: US1 数据浏览（后端）

- [ ] **T002** [US1] store.ListAllApps（admin 全量应用清单）
  - 目标文件：`internal/store/apps.go`（+ListAllApps）、`internal/store/apps_test.go`（若存在则追加，否则并入 T003 测试覆盖）
  - 前置依赖：无（可与 T001 并行）
  - 完成标准：返回全部应用（含 draft/unpublished），按创建时间倒序
  - 验证：`go test -p 1 -count=1 ./internal/store/`
- [ ] **T003** [US1] dataapi 只读四端点（apps/tables/schema/records）
  - 目标文件：新增 `internal/dataapi/handlers.go`、`internal/dataapi/service.go`、`internal/dataapi/handlers_test.go`
  - 前置依赖：T001、T002
  - 完成标准：契约四端点实现；RequireManage 门禁；limit 枚举/offset/filter 三参数同缺同现/op 与列类型匹配校验；records 固定 id.desc + count=exact；权限矩阵测试（member 403、他人 owner 403、admin 全通、未认证 401）
  - 验证：`go test -p 1 -count=1 ./internal/dataapi/`
- [ ] **T004** [US1] main.go 装配 + e2e M2 只读断言组
  - 目标文件：`cmd/appdock/main.go`、`scripts/e2e.sh`
  - 前置依赖：T003
  - 完成标准：dataapi 挂到 Router（svc/engine/issuer/postgrestURL/recorder）；e2e 新增：owner 网页 API 列表/表计数/结构/分页过滤命中、member 直连 403、他人 owner 403；既有 57 断言不回归
  - 验证：`make e2e`

### Phase C: US2 单条删除（后端）

- [ ] **T005** [US2] dataapi DELETE + 审计
  - 目标文件：`internal/dataapi/handlers.go`、`internal/dataapi/service.go`、`internal/dataapi/handlers_test.go`
  - 前置依赖：T003
  - 完成标准：主键正整数校验；affected=0→404"记录不存在"；成功/失败均写审计 data.delete（detail 含 id/app/table，失败带 reason）；测试覆盖删除成功、重复删除 404、member 403、审计落库断言
  - 验证：`go test -p 1 -count=1 ./internal/dataapi/`
- [ ] **T006** [US2] e2e 删除链路断言
  - 目标文件：`scripts/e2e.sh`
  - 前置依赖：T004、T005
  - 完成标准：e2e 新增：网页删除→affected=1→审计含 data.delete→应用 /rest 查询该行消失（US2.5）→重复删除 404
  - 验证：`make e2e`

### Phase D: US1+US2 前端

- [ ] **T007** [P][US1] api.ts 客户端函数与类型
  - 目标文件：`web/portal/src/lib/api.ts`、`web/portal/src/lib/api.test.ts`
  - 前置依赖：契约（可与后端并行）
  - 完成标准：listDataApps/listDataTables/getTableSchema/listRecords/deleteRecord 五函数 + TS 类型；错误解析沿用统一 ApiError；用例覆盖参数拼接与错误分支
  - 验证：`cd web/portal && npx vitest run src/lib/api.test.ts`
- [ ] **T008** [US1] Data.tsx 浏览页 + 导航/路由
  - 目标文件：新增 `web/portal/src/pages/Data.tsx`、`web/portal/src/Data.test.tsx`；修改 `web/portal/src/App.tsx`
  - 前置依赖：T007
  - 完成标准：选应用→表清单（含记录数）→列结构+记录分页（20/50/100、翻页保持过滤）+单列过滤（text 包含/其余精确）；长值截断可展开、时间本地化、bool ✓/✗、null 灰字；空态；导航入口 admin 或有可管理应用才显示；member 直连显示无权限空态
  - 验证：`cd web/portal && npx vitest run src/Data.test.tsx && npm run check`
- [ ] **T009** [US2] 行内两步删除 + 审计页选项
  - 目标文件：`web/portal/src/pages/Data.tsx`、`web/portal/src/Data.test.tsx`、`web/portal/src/pages/Audit.tsx`、`web/portal/src/Audit.test.tsx`
  - 前置依赖：T008
  - 完成标准：删除→行内"确认删除/取消"两步确认；取消零请求；成功刷新当前页；404 提示"记录不存在"并刷新；Audit action 下拉 +data.delete（"数据删除"）
  - 验证：`cd web/portal && npm run check`

### Phase E: Polish & Converge

- [ ] **T010** [Polish] 全量回归 + 文档 + 浏览器演示
  - 目标文件：`docs/quickstart.md`；演示截图（项目目录，不入库）
  - 前置依赖：T001–T009
  - 完成标准：`go test -p 1 -count=1 ./...` 全绿、`make e2e` 全绿（57+M2）、门户与模板 check/build 全绿；quickstart 补数据管理一句；演示环境浏览器走 US1/US2 截图（浏览/过滤/删除/审计）
  - 验证：上述命令实跑 + 截图交付
- [ ] **T011** [Polish] Converge 回写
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

（随批次追加）
