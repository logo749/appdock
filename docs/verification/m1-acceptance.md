# AppDock M1 验收报告（001-app-lifecycle-mvp）

**日期**: 2026-12-31 | **结论**: **通过（含 2 项明示残留，均已获用户豁免或属环境限制）**
**验证环境**: 开发 VM（Ubuntu 22.04 x86_64，glibc 2.35，Go 1.27.5，Node 22.24.0）；真实 PostgreSQL 17.12（zonky 便携）+ 真实 PostgREST v18.0 + 真实平台二进制。

## 终验命令与结果（2026-12-31 实跑）

| 命令 | 结果 |
|------|------|
| `APPDOCK_TEST_DSN=… go test -p 1 -count=1 ./...` | ✅ 11 包全绿（强制重跑非缓存；apps/audit/auth/config/datatoken/mcpserver/modeling/publish/store/web） |
| `make e2e`（scripts/e2e.sh，真实双服务+curl/MCP） | ✅ **PASS=57 FAIL=0**（建号→登录→双用户双应用→建表→MCP 上传发布→门户列表→数据 CRUD→跨应用拒绝→回滚→下架上架→审计→日志/水位→优雅退出） |
| `cd web/portal && npm run check` | ✅ tsc + vitest 36/36 + vite build（bundle 464.67KB / gzip 143.14KB） |
| `cd template/app && npm run check` | ✅ tsc + vitest 14/14 + vite build（bundle 292.41KB / gzip 91.72KB） |
| `bash -n deploy/install.sh` + `--check` + 干净目录 `--no-service` 安装演练 | ✅（T029：initdb→迁移→健康检查一次通过；9 项功能验收全过；`--stop` 端口释放） |
| npm 快照净室构建（仅源码+快照，零网络） | ✅ 模板与门户 `npm run build` 均成功（T029） |

## SC 逐条证据

### SC-001 员工独立完成开发到发布闭环 —— ✅（脚本模拟；OpenCode 真机部分豁免）
- 证据：B13/US2 Checkpoint E2E 17/17（全新账号→下载接入包→MCP 建应用建表→模板页面→本地 vite dev 预览 CRUD）；B18/US4 Checkpoint 31/31；终验 `make e2e` 57/57 覆盖全链路。
- Agent 侧以**脚本 MCP 客户端**模拟（go-sdk 进程内客户端 + 真实 HTTP 无状态会话均验证）；skill/SKILL.md 提供 8 步工作流+错误码处置表，docs/quickstart.md 提供人读全流程。
- **残留（用户豁免 2026-12-30，T009）**：OpenCode 真机连接未在开发者环境实测；建议用户首次部署时按 quickstart 第 4 节用真实 OpenCode 复核一次。"1 个工作日"为真实用户指标，待实际使用验证。

### SC-002 发布 ≤60s 生效 + 双通道一致 —— ✅
- 证据：B15/B16 E2E——publish 返回后静态 URL **立即**返回新版本内容（秒级，远小于 60s）；B16 28/28 实证同一 zip 经 MCP 与网页 multipart 发布后 HTML 逐字一致、channel 分别标记 mcp/web；TestRelease 并发×2 串行无版本错乱。

### SC-003 跨应用/未认证拒绝率 100% —— ✅
- 证据（双层）：MCP 工具层他人应用 FORBIDDEN_APP（TestSchemaTools/TestDataTools/TestLogs/e2e）；数据层 A 应用 token + B 应用 Profile → 403（GRANT 硬隔离，TestIsolation + e2e 实证）；SET ROLE 跨 schema 42501（modeling 测试双向）。
- 未认证：门户 API/`/rest`/`/mcp`/审计/上传全路径 401 统一格式（各批测试 + e2e + T029 安装实例验收）；token 过期/篡改/吊销/禁用即时拒绝（auth/datatoken/keys 测试）。

### SC-004 回滚 ≤10s 生效 —— ✅
- 证据：B19 e2e 回滚段——rollback 返回后静态内容立即恢复 v1（秒级）；TestRollback（幂等/NOT_FOUND/FORBIDDEN_APP/审计）+ TestGC（current 与最新版永不删）。

### SC-005 断网服务器按文档部署全功能可用 —— ✅（模拟断网；生产路径 1 项环境限制）
- 证据：T029 干净目录完整安装演练——物料全部本地化（offline/pg17 + offline/postgrest + bin/appdock），安装器**零网络调用**（设计审查+演练实证）；安装后实例 9 项功能验收全过（首登改密/建号/skillpack/门禁/健康水位）。
- **残留（环境限制，tasks.md 偏差㉒）**：开发 VM 非 root 且无 systemd，`install.sh` 的 root+systemd 生产路径（useradd/su/systemctl）仅静态审查，`--no-service` 全链路已实测；首次生产安装请先 `--check`。真实断网服务器验收待用户环境执行 quickstart 第 2 节。

### SC-006 门户与应用页面打开 ≤2s（≤50 用户/≤100 应用）—— ✅（回环实测，内网余量充足）
- 证据（终验性能探针，真实二进制）：门户 `/` 8.8ms、`/login` 1.7ms、应用静态页 1.2ms、300KB 静态资源 1.7ms；门户 bundle gzip 143KB、模板 gzip 92KB，assets 指纹资源 immutable 缓存。
- 说明：回环测量不含内网 RTT 与浏览器渲染；按 gzip 体积与毫秒级服务端耗时，内网 ≤2s 余量充足；50 并发压测未做（M1 规模假设下 Go 静态服务无瓶颈风险）。

### SC-007 非法产物包拒绝率 100% 且明示原因 —— ✅
- 证据：TestValidate **16 非法用例**逐错误码断言（缺 app.json/非法 JSON/name 不匹配/semver 非法/入口缺失/越权表/超 50MB/zip-slip/软链/绝对路径等），每例返回明确 code+message；网页通道 422 MANIFEST_APP_MISMATCH 实证（B16）；MCP 通道同包同拒（B15）。

## US Checkpoint 汇总

| US | Checkpoint | 达成批次 |
|----|-----------|---------|
| US1 账号与登录 | 建号→登录→未登录拒→错密限速 | B8（+B7 后端） |
| US2 Agent 接入与开发 | 接入包→连接→建应用建表→模板预览 CRUD | B13 |
| US3 双通道发布 | 同包双通道一致+非法包全拒 | B16 |
| US4 门户展示与使用 | 双应用数据互不可见+完整闭环 | B18 |
| US5 版本与回滚 | v1→v2→回滚 v1 秒级恢复+审计 | B19 |
| US6 下架与审计 | 下架隐藏数据保留+审计可查 | B20 |

FR-001~012 覆盖矩阵见 tasks.md（无遗漏、无孤儿任务）；T001–T030 全部完成（T009 用户豁免 ⊘）。

## 残留项清单（明示）

1. **OpenCode 真机连接**（T009，用户豁免）：以脚本 MCP 客户端模拟验收；建议用户环境按 quickstart 复核。
2. **root+systemd 生产安装路径**（偏差㉒，环境限制）：`--no-service` 已全链路实测；生产首装先 `--check`。
3. SC-001"1 个工作日"与 SC-006 内网真实体验为上线后真实用户指标，当前以模拟与回环测量佐证。
