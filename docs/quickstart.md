# AppDock 快速上手（离线单机部署 → Agent 开发 → 发布）

适用：单机 Linux x86_64（glibc≥2.17）、**服务器完全离线**、无 Docker/K8s/nginx、内网域名访问。
架构：Go 单二进制（门户+管理 API+MCP+应用静态托管+`/rest` 反代）+ 便携 PostgreSQL 17 + PostgREST v18，三个 systemd 原生服务。

## 1. 有网开发机准备安装包

```bash
# 代码 + 前端产物 + 平台二进制（门户 dist 内嵌进二进制，服务器无需 Node/Go）
cd web/portal && npm ci && npm run build && cd ../..
make build                      # 产出 bin/appdock

# 离线物料（来源/版本/sha256 见 deploy/offline-manifest.md）
#   offline/pg17/               zonky PostgreSQL 17.12 便携二进制（jar 解压）
#   offline/postgrest           PostgREST v18.0 静态二进制

# 前端依赖快照（供离线开发机复现构建；服务器不需要）
bash scripts/make-npm-snapshot.sh   # 产出 offline/npm-snapshot.tar.gz
```

把**整个仓库目录（含 offline/ 与 bin/appdock）**打包拷贝到服务器（U 盘/内网传输均可）。

## 2. 服务器安装（root）

```bash
bash deploy/install.sh --check    # 预检：OS/arch/端口/物料，缺物料即失败
bash deploy/install.sh            # 完整安装
```

安装器做的事（全程零网络）：
1. 物料落位 `/opt/appdock/{bin,pg,etc,data}`；
2. 生成 `etc/appdock.env`（随机 JWT 密钥、初始管理员密码、`APPDOCK_PUBLIC_URL`）与 `etc/postgrest.conf`（共享 JWT 密钥），权限 600；
3. `initdb`（超级用户 `appdock_admin`，仅回环 trust；直接使用 initdb 自带 `postgres` 维护库——zonky 精简包无 psql/createdb，平台对象全部在 `platform` 与应用 `app_%` schema 内）；
4. 安装并启动 systemd 服务（顺序：`appdock-postgresql` → `appdock`（启动即幂等迁移，创建 authenticator 角色）→ `appdock-postgrest`）；
5. 健康检查通过后打印门户地址与初始管理员密码。

可覆盖：`APPDOCK_PREFIX`（默认 /opt/appdock）、`APPDOCK_PORTS`（默认 "8080 3000 5433"）、`APPDOCK_PUBLIC_URL`（**生产建议设为内网域名**，如 `http://apps.corp.example:8080`）。重复执行安装幂等：已有 PGDATA/env 不重置。

非 systemd/非 root 环境（开发机演练）：`APPDOCK_PREFIX=/path APPDOCK_PORTS="18080 13000 15432" bash deploy/install.sh --no-service`，停止用 `--stop`。

### 内网域名与端口

- 内网 DNS 把域名（如 `apps.corp.example`）A 记录指向服务器 IP；平台直接监听 `0.0.0.0:8080`，无 nginx。
- 访问 `http://apps.corp.example:8080`；若要用 80 端口，`APPDOCK_PORTS="80 3000 5433"` 重装或改 env 后重启。
- PostgREST(3000)/PG(5433) 仅绑定 127.0.0.1，不对外。

### 安全说明（M1 简化认证的边界）

- PG 仅回环 + trust：同机任意本地用户可连库。单机内网工具平台可接受；若服务器有多租户本地账号，请自行收紧 pg_hba。
- 平台账号：管理员建号 + 首登强制改密 + bcrypt + 登录限速；应用数据经 GRANT 硬隔离（跨应用 100% 拒绝）。
- `etc/appdock.env` 含 JWT 密钥与初始密码（600）；管理员改密后删除 `APPDOCK_INITIAL_ADMIN_PASSWORD` 行。

## 3. 管理员初始化

1. 浏览器打开门户，用安装输出中的 `admin / adk-…` 登录（首登强制改密，新密 ≥10 字符）。
2. 「用户管理」为每位开发者建号（member），下发初始密码。
3. 「审计日志」可查登录/建模/发布/回滚/下架/数据删除等 19 类操作。

## 4. 开发者：本地 OpenCode Agent 开发应用

1. 开发者登录门户 →「接入凭据」下载接入包（zip：SKILL.md + conventions.md + 含本人 key 的 mcp-config.json + 应用模板）。**一人一 key，重新下载即轮换，旧 key 立即失效**。
2. 把 mcp-config 内容合入本地 OpenCode 配置（remote MCP，url 指向 `http://<内网域名>:8080/mcp`）。
3. Agent 按 SKILL.md 工作流：`create_app` → `create_table` → 基于模板开发页面 → 本地 `npm run dev` 预览（离线开发机先解压 npm 快照：仓库根 `tar xzf offline/npm-snapshot.tar.gz`，无需 npm install）→ `create_upload` + curl PUT 直传 + `publish_app`。
4. 排障：`get_logs {kind:"publish"}` 查本人应用发布/校验日志；发布出参带 `disk_warning` 表示服务器磁盘水位超 90%，应用已发布成功但应通知管理员清理。

无 Agent 时也可网页手工发布：门户「发布应用」拖拽 dist.zip（zip 根须含 app.json）。

## 5. 日常运维

```bash
systemctl status appdock appdock-postgresql appdock-postgrest
journalctl -u appdock -f                  # 平台运行日志（MCP get_logs kind=server 亦可查，仅 admin）
curl -s http://127.0.0.1:8080/api/health  # {"status":"ok","disk_usage_pct":…,"version":…}
```

- **版本回滚**：门户「版本历史」或 MCP `rollback_app`（≤10s 生效）；每应用保留最近 10 版，current/最新版永不 GC。
- **下架**：门户「版本历史」下架按钮——门户隐藏、数据保留、可重新上架。
- **数据管理**（M2）：门户「数据管理」页可浏览本人应用（admin 全部）的数据表——表清单含实时记录数、列结构、分页（20/50/100）与单列过滤（文本包含/其余精确），并可按主键两步确认删除单条记录；删除记入审计 `data.delete`，浏览不记审计。入口仅应用负责人或 admin 可见。
- **备份**：zonky 精简包无 pg_dump。停服后文件级备份：`systemctl stop appdock appdock-postgrest appdock-postgresql`，打包 `/opt/appdock/data/`（PGDATA+应用产物）与 `/opt/appdock/etc/`（密钥），再起服。
- **升级**：开发机重新 `make build`，替换 `/opt/appdock/bin/appdock` 后 `systemctl restart appdock`（迁移自动幂等执行；应用产物与数据不受影响）。
