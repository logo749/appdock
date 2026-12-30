# AppDock Constitution

> 状态：已批准（2026-12-30，与 001 号 spec 一并经用户确认）

## Core Principles

### I. 规格先行（Spec-First）
所有行为变化必须走 spec → plan → tasks → implement 四阶段；每一阶段未经用户明确回复"确认"，不得编写或修改业务代码。实现结果回写规格，规格是事实源。（来源：用户 SDD 门禁要求）

### II. 离线优先（Offline-First）
目标服务器不可出网。一切运行依赖必须可离线搬运；应用构建发生在开发机侧，服务器端零构建、零外网拉取。安装文档必须覆盖完整离线流程。（来源：用户环境约束）

### III. 单机无容器（Single-Host, No Containers）
平台部署在单台 Linux 服务器上，以原生进程方式运行，不引入 Docker/K8s 等容器运行时。组件数量最小化，能不加的组件一律不加。（来源：用户明确要求）

### IV. 权限从简（Simple-by-Default Permissions）
仅两种角色（管理员/普通用户）；应用直发上架，无审核流。认证实现极简，但凭据契约（声明字段、有效期、作用域）一次定标准，为将来接入企业 SSO 保留升级路径。（来源：用户"权限先简化"）

### V. 复用优先（Reuse over Rebuild）
后端语言为 Go（用户指定）。其余组件优先选用宽松许可证、无商业功能墙、可离线部署的成熟开源件；自研范围收敛在平台契约层（发布服务、建模工具面、Skill 包）。（来源：用户选型讨论共识）

### VI. 文档即仓库（Docs in Repo）
specs/ 目录为唯一事实源，全部工件（constitution/spec/plan/tasks）入库；正文中文、编号标识符英文（US/FR/SC/T）；进度汇报引用编号保证可追溯。（来源：用户"文档都放仓库里" + SDD 技能约定）

## Additional Constraints

- 第一优先支持的本地 Agent 客户端：OpenCode（用户指定）。
- 用户访问方式：内网域名（DNS 解析由用户方提供）。
- 应用间数据必须相互隔离；未认证请求一律拒绝。
- 许可证红线：不引入按公司规模/席位收费或功能墙组件。

## Development Workflow

1. 四阶段门禁：spec.md 确认 → plan.md 确认 → tasks.md 确认 → 分批实现（每批 1–2 个原子任务，跑验证后申请下一批）。
2. 每批实现必须运行对应测试/构建命令，并对照 spec 的 SC 逐条自检后汇报。
3. 提交信息引用编号（如 `T003: ...` / `FR-008`）；主分支 main。
4. 实现中发现规格错误：停下来改 spec，重大变更需用户确认，禁止代码悄悄偏离规格。

## Governance

本 constitution 优先于其他实践约定；修订需记录变更理由并经用户确认；所有 plan 的 Constitution Check 以本文件为准。

**Version**: 1.0.0 | **Ratified**: 2026-12-30 | **Last Amended**: 2026-12-30
