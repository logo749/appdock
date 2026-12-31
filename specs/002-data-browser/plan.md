# Implementation Plan: 数据管理 —— 网页端表数据浏览与单条删除

**Feature**: `002-data-browser` | **Created**: 2026-12-31 | **Spec**: [spec.md](spec.md)（已确认）
**Status**: Implemented

## Summary

在 M1 既有架构内做纯增量迭代：把 MCP 数据工具已验证的 PostgREST 内部通道抽取为共享包 `internal/datax`，在其上新增 5 个会话鉴权的网页 API（`internal/dataapi`），前端新增 1 个「数据管理」页面（复用 shadcn/ui 现有组件，**零新增 npm 依赖**）。权限完全复用 `apps.Service.RequireManage`（负责人/admin），删除写入现有审计（新 action `data.delete`）。无数据库迁移、无新进程/组件、不改发布链路。

## Technical Context

- **语言/运行时**：Go 1.27（后端）；React 19 + TypeScript + Vite（门户，沿用 M1）。
- **数据通道**：PostgREST v18 内部回环调用（M1 `pgrstCall` 同款：应用数据 token + Accept/Content-Profile 头，GRANT 硬隔离不变）。
- **表结构来源**：`modeling.Engine.ListTables / DescribeTable`（读平台镜像表，不查 information_schema，M1 已实现）。
- **记录总数**：PostgREST `Prefer: count=exact` + `Content-Range` 响应头（通道需新增 count 支持）。
- **前端组件**：shadcn/ui 现有 button/card/input/table + 原生 select（Publish 页同款）；确认弹窗用行内两步确认（不引入 dialog 依赖）。
- **测试**：go test（httptest + 测试 PG）、vitest（门户）、scripts/e2e.sh 扩展 M2 断言。
- **约束**：服务器离线（宪法 II）→ 前端不得新增任何 npm 包；单机无容器（宪法 III）→ 不加组件。

## Constitution Check

| 原则 | 结论 | 说明 |
|---|---|---|
| I 规格先行 | ✅ | spec 已经用户确认（本 plan 为其产物）；实现前过 tasks 门禁 |
| II 离线优先 | ✅ | 零新增依赖（Go 侧仅内部包重组；前端零新 npm 包）；无网络调用新增 |
| III 单机无容器 | ✅ | 无新进程/组件，仍是 3 个 systemd 服务 |
| IV 权限从简 | ✅ | 复用 RequireManage（owner/admin），不新增角色；网页删除仅按主键单行 |
| V 复用优先 | ✅ | 数据通道/建模引擎/审计/鉴权/UI 组件全部复用；自研仅 5 个薄 handler + 1 页面 |
| VI 文档即仓库 | ✅ | 002 目录 spec/plan/tasks/contracts 全入库 |

无违例，Complexity Tracking 留空。

## Key Decisions

### D1. 数据访问路径：抽取共享包 internal/datax（推荐）★核心决策

M1 的 `pgrstCall / renderFilter / pgrstError` 目前是 `internal/mcpserver` 私有函数。三个候选：

| 方案 | 做法 | 优点 | 缺点 | 结论 |
|---|---|---|---|---|
| **A 抽取共享包** | 把通道函数迁至 `internal/datax`（导出），mcpserver 与 dataapi 共同调用 | 单一实现，过滤渲染/重试/错误映射只维护一份；MCP 行为不变由既有测试背书 | 需一次纯重构（移动+改引用） | **推荐** |
| B 网页侧复制实现 | dataapi 自写一份 PostgREST 调用 | 不动 MCP 代码 | 违反宪法 V；两份过滤渲染逻辑必然漂移 | 弃 |
| C 进程内调 MCP 工具 | web handler 构造 MCP 调用取 structuredContent | 零重构 | 绕 MCP 框架序列化/鉴权上下文，耦合脆弱、性能差 | 弃 |

重构边界：仅移动 `pgrstCall`（含 PGRST205 退避重试）、`renderFilter`、`pgrstError`、`filterArg`、列名正则；mcpserver 内保留薄别名，**MCP 对外行为与错误文案零变化**（既有 go test + e2e 57 断言回归背书）。datax 新增能力仅两项：`Prefer: count=exact` 选项与 `Content-Range` 解析（MCP 路径不启用，行为不变）。

### D2. 网页 API 面：5 个薄端点，全部挂 RequireManage

新包 `internal/dataapi`，经 `rt.API()` 注册（自动 CORS + 会话鉴权 + 禁用/改密检查，与 M1 管理面一致）：

| 端点 | 语义 | 复用点 |
|---|---|---|
| `GET /api/data/apps` | 可管理应用清单：owner→本人全部应用（含 draft/unpublished）；admin→全部应用 | store.ListMyApps；admin 需新增 store.ListAllApps（一条 SELECT） |
| `GET /api/data/{slug}/tables` | 表清单 + 每表记录数 | RequireManage → Engine.ListTables + datax count（limit=1 逐表取 Content-Range） |
| `GET /api/data/{slug}/tables/{table}/schema` | 列结构（名/类型/可空/默认/唯一） | RequireManage → Engine.DescribeTable |
| `GET /api/data/{slug}/tables/{table}/records` | 分页记录 + 过滤后总数；`limit∈{20,50,100}`、`offset≥0`、`order` 固定 `id.desc`；过滤参数 `filter_col/filter_op/filter_value`，op 仅 `eq`（int/bigint/numeric/bool/date/timestamptz/uuid）或 `like`（text，渲染为 `*value*` 包含匹配） | RequireManage → datax 查询（renderFilter 白名单 + URL 编码，无 SQL 拼接） |
| `DELETE /api/data/{slug}/tables/{table}/records/{id}` | 按主键删单行；id 必须为正整数；affected=0 → 404 NOT_FOUND「记录不存在」；affected=1 → 审计 | RequireManage → datax DELETE（`id=eq.<id>`）+ audit.Recorder |

设计要点：
- **网页删除只接受主键**，不透传任意 filter——从接口形态上杜绝批量删除（FR-006）。
- 审计 entry：`action="data.delete"`，object=`table/<slug>/<table>`，detail 含 `{"id":<id>,"app":<slug>,"table":<table>}`，成功/失败均记（失败带原因）；浏览不记审计（FR-007）。
- 错误契约沿用 M1 `{"error":{"code","message"}}`；越权统一 FORBIDDEN_APP/403，未认证 401，参数非法 VALIDATION/400。
- 表清单计数：每表一次 `limit=1&count=exact` 请求，应用表数上限 30（M1 建模约束内），串行 ≤30 次回环调用，万行级 count 为 PG 顺序计数，SC-004 口径内可接受；不做缓存（数据实时性优先）。

### D3. 前端：单页面三栏渐进展开，零新依赖

`pages/Data.tsx`（路由 `/data`）：
1. **应用选择**：原生 select（Publish 页同款样式），数据源 `GET /api/data/apps`；空清单显示"暂无可管理的应用"空态。
2. **表清单**：Table 组件两列（表名/记录数），行点击选中。
3. **表视图**：上方 Card 内列结构 Table（列名/类型/可空/默认/唯一）；下方记录 Table：
   - 分页：上一页/下一页 Button + `第 x/y 页`（total 计算）+ 每页条数 select（20/50/100）；翻页保持过滤条件。
   - 过滤：列 select + 值 input + 应用/清除 Button；text 列提示"包含匹配"，其余"精确匹配"；切换表时重置过滤与页码。
   - 单元格：长值截断（max-width + truncate），点击行内展开全文；timestamptz 按 `toLocaleString()` 本地时区；bool 渲染 ✓/✗；null 渲染灰字 `NULL`。
   - 删除：行尾「删除」Button → 该行原地变为「确认删除 / 取消」（两步确认，满足 FR-006 二次确认，无需 dialog 组件）；确认后调 DELETE，成功刷新当前页，404 提示"记录不存在"并刷新。
4. **导航入口**：App.tsx 增「数据管理」Link，显示条件 `role==='admin' || dataApps.length>0`（react-query 共享 `["data-apps"]` 查询，导航与页面同源）；member 无应用时入口隐藏，直连 `/data` 显示无权限空态，接口层 403 兜底（US1.5）。
5. **审计页**：Audit.tsx 的 action 下拉常量表增加 `data.delete`（显示名"数据删除"）。

状态管理沿用 react-query + useState（M1 模式）；api.ts 增 5 个函数与对应 TS 类型。

### D4. 契约文档

参数级契约产出 `specs/002-data-browser/contracts/data-api.md`（阶段 3 与 tasks 一并交付）；001 的 rest-api.md 不回改（M1 已 Implemented，002 契约独立成文并交叉引用）。

## Project Structure（文件清单）

```text
新增：
  internal/datax/channel.go            # D1 共享通道（自 mcpserver 迁入 + count 扩展）
  internal/datax/channel_test.go       # 通道单测（含 count/like 渲染）
  internal/dataapi/handlers.go         # 5 端点注册与参数解析
  internal/dataapi/service.go          # 门禁/查询/删除/审计编排
  internal/dataapi/handlers_test.go    # httptest：权限矩阵/分页过滤/删除 404/审计落库
  web/portal/src/pages/Data.tsx        # 数据管理页
  web/portal/src/Data.test.tsx         # 页面测试（沿用现有 vitest 模式）
  specs/002-data-browser/contracts/data-api.md
修改：
  internal/mcpserver/tools_data.go     # 改为委托 datax（行为零变化）
  internal/store/apps.go               # +ListAllApps（admin 用）
  cmd/appdock/main.go                  # 装配 dataapi（svc/engine/issuer/recorder/postgrestURL）
  web/portal/src/lib/api.ts            # +5 函数与类型
  web/portal/src/api.test.ts（现 lib/api.test.ts）  # +新函数用例
  web/portal/src/App.tsx               # 导航入口 + /data 路由
  web/portal/src/pages/Audit.tsx       # action 选项 +data.delete
  web/portal/src/Audit.test.tsx        # 选项断言更新
  scripts/e2e.sh                       # +M2 断言组（见验证策略）
  docs/quickstart.md                   # 管理面功能清单补「数据管理」一句
不动：
  数据库 schema/迁移、发布链路（publish/*）、/rest 反代、/mcp 对外行为、应用模板
```

## 核心数据结构与接口契约（摘要，参数级定义在 contracts/，阶段 3 一并产出）

```go
// internal/datax
type Filter struct { Col, Op string; Value any }          // 自 mcpserver.filterArg 迁入
func Call(ctx, client, base, issuer, uid, slug, method, table string,
          query url.Values, body any, opts ...Option) (status int, body []byte, total int64, err error)
// opts: WithCount() → Prefer 追加 count=exact，total 解析自 Content-Range；MCP 调用不传 opts，行为不变

// internal/dataapi 响应（JSON）
GET apps    → {"items":[{"slug","display_name","status","owner_name"}]}
GET tables  → {"items":[{"table","rows"}]}
GET schema  → {"columns":[{"name","type","nullable","default","unique"}]}
GET records → {"rows":[…],"total":N,"limit":L,"offset":O}
DELETE      → {"affected":1}；404 {"error":{"code":"NOT_FOUND","message":"记录不存在"}}
```

## 对现有模块的兼容性影响

- **MCP**：纯内部重构，工具入参/出参/错误文案不变；mcpserver 既有单测 + e2e 全量回归必须保持绿。
- **数据库**：零迁移。审计表 action 为文本列，新值 `data.delete` 直接可写可筛。
- **前端**：导航对 member（无应用）不变；admin/owner 多一个入口。现有页面零改动（Audit 仅加一个下拉选项）。
- **部署**：单二进制替换即升级（M1 升级路径不变）；离线物料无变化。
- **性能**：新增查询全部走回环 PostgREST，与 M1 应用运行时同通道；count=exact 在万行级为毫秒—百毫秒级。

## 潜在风险与回滚方式

| 风险 | 等级 | 缓解 | 回滚 |
|---|---|---|---|
| datax 重构引入 MCP 回归 | 中 | 迁移不改逻辑；mcpserver 单测 + e2e 57 断言全量回归；重构与新增分两个独立 commit | revert 重构 commit，重编译部署 |
| count=exact 大表慢 | 低 | SC-004 口径 ≤1 万行；表清单计数串行上限 30 表；e2e 加万行探针（可选） | 无需回滚，后续可换 estimate（Non-Goal 本期不做） |
| like 值含 `*`/`,` 等 PostgREST 保留字符 | 低 | renderFilter 既有转义 + URL 编码；只读且限本人应用，无注入面；单测覆盖特殊字符 | — |
| 误删数据 | 低 | 两步确认 + 仅主键单行 + 审计留痕（物理删除是 spec 明确口径） | 数据不可恢复（spec Non-Goal 无回收站）；审计可追责 |
| 导航入口条件查询失败 | 低 | react-query 失败时入口隐藏（fail-closed），页面直连仍被接口 403 兜底 | — |

整体回滚：功能纯增量，revert 002 相关 commit 并替换二进制即回到 M1；无数据结构变更，无需数据回滚。

## 验证策略（对应 spec SC）

1. **go test ./...**：datax 单测（count/过滤渲染/特殊字符）、dataapi 权限矩阵（member 403 / 他人 owner 403 / admin 全通）、删除 404 与审计落库断言。
2. **门户 vitest + build**：Data.tsx 交互（选应用→表→过滤→翻页→两步删除）、导航入口条件、Audit 新选项；gzip 体积增幅记录。
3. **e2e 扩展（M2 断言组）**：owner 建表插数 → 网页 API 浏览/过滤/分页 → member 直连 403 → 删除 → 审计含 data.delete → 应用 /rest 查询该行消失（US2.5）→ MCP 既有 57 断言不回归（SC-005）。
4. **浏览器端到端演示**：复用 M1 演示环境走 US1/US2 全流程截图（交付物）。

## Complexity Tracking

无宪法违例，无需豁免。

## Actual Deviations *(Converge 阶段回写)*

1. **T002 取消（复用既有查询）**：实现时发现 `store.ListVisibleApps(ctx, uid, isAdmin=true)` 已返回全量应用（ORDER BY id），`ListMyApps` 返回本人全部状态（含 draft/unpublished）。dataapi 的 apps 清单直接复用这两个查询，未新增 `store.ListAllApps`。对契约出参无影响。
2. **PostgREST count=exact 返回 206**：plan 未预见 PostgREST 在 `Prefer: count=exact` 时返回 **206 Partial Content** 而非 200。dataapi 的 Tables/Records 状态判断接受 200/206（datax.WithCount 解析 Content-Range 不受影响）。
3. 其余实现与 plan/契约一致；前端零新增 npm 依赖（离线宪法守住）。
