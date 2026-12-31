# AppDock 离线物料清单（offline-manifest）

目标服务器**完全离线**：所有物料在有网开发机下载/构建后随包交付。本清单记录来源、版本与校验和。
物料统一放置于仓库根 `offline/`（已 gitignore，不入库；交付时随安装包拷贝）。

## 物料表

| 物料 | 版本 | 来源 | sha256 | 备注 |
|------|------|------|--------|------|
| PostgreSQL 便携二进制 | 17.12（zonky 打包 17.12.0） | https://repo1.maven.org/maven2/io/zonky/test/postgres/embedded-postgres-binaries-linux-amd64/17.12.0/embedded-postgres-binaries-linux-amd64-17.12.0.jar | `7a8951dc117490f2d4161600836c8b1055306aff86e0a472aad55457651e5cbd`（jar） | jar 内为 postgres-linux-x86_64.txz，解压得 `pg17/`；glibc≥2.17 兼容；仅含 initdb/pg_ctl/postgres，**建库由 appdock 二进制完成**（T029） |
| PostgREST 静态二进制 | v18.0 | https://github.com/PostgREST/postgrest/releases/download/v18.0/postgrest-v18.0-linux-static-x86-64.tar.xz | `28729c0247706677e65ceeeea73f39601eddcd86006721593c888dc031e93776` | 静态链接无运行时依赖；要求 PG≥15；解压得 `postgrest` |
| appdock 平台二进制 | 随仓库 commit 构建 | 开发机 `make build`（需 Go≥1.26、Node≥22；先 `cd web/portal && npm run build` 再 make build 以嵌入最新门户） | 构建时 `sha256sum bin/appdock` 记录 | 内嵌门户 dist；单文件部署；install.sh 校验存在性 |
| 门户前端产物 | 随仓库构建 | `cd web/portal && npm run check` | 构建时记录 | 已内嵌进 appdock 二进制，服务器无需 Node |
| npm 依赖快照 | 随仓库构建 | 开发机 `bash scripts/make-npm-snapshot.sh`（打包两工程 package-lock.json + node_modules，排除 .vite 缓存） | 生成时写入 `offline/npm-snapshot.sha256` | 供**离线开发机**解压后直接 `npm run build`（零网络）；服务器不需要；**不入库**（体积原因，见 tasks 执行记录 B2） |
| systemd units / postgrest.conf / install.sh | 随仓库 | `deploy/` | git 保证 | install.sh 安装为 `appdock-postgresql / appdock / appdock-postgrest` 三个 unit（加前缀避免与发行版 postgresql.service 冲突）；启动顺序 PG→appdock（迁移建 authenticator）→PostgREST |

## PostgreSQL 选型实测记录（2026-12-30）

1. **theseus-rs/postgresql-binaries 17.12.0 GNU 构建**：在 Ubuntu 22.04（glibc 2.35）实测失败——`GLIBC_2.36 not found`（libstdc++ 依赖）。放弃。
2. **theseus-rs 17.12.0 musl 构建**：ELF 解释器为 `/lib/ld-musl-x86_64.so.1`，包内未捆绑该加载器，glibc 系统无法直接执行（需 root 安装 musl loader）。放弃。
3. **zonky embedded-postgres-binaries（Maven Central）**：glibc≥2.17 兼容，实测 `postgres --version` = 17.12 正常。**采用**。
   - 代价：精简包无 psql/createdb；建库/建角色改由 appdock 二进制与 install.sh 用 SQL 完成（对离线部署反而更自洽）。

## 服务器目录约定（install.sh 落地，T029 定稿）

```
/opt/appdock/
├── bin/appdock            # 平台二进制
├── bin/postgrest          # PostgREST
├── pg/                    # PG 便携二进制（pg17 内容）
├── etc/appdock.env        # 平台环境变量（随机 JWT 密钥+初始管理员密码，600）
├── etc/postgrest.conf     # 由 deploy/postgrest.conf 替换 JWT 占位生成（600）
├── run/                   # --no-service 演练模式的 PID 与日志
├── data/pg/               # PGDATA（initdb -U appdock_admin --auth=trust，仅回环）
└── data/apps/             # 应用版本产物（APPDOCK_DATA_DIR）
```

端口：8080（平台，0.0.0.0，对外经内网域名）/ 3000（PostgREST，仅回环）/ 5433（PG，仅回环 trust）。
数据库：直接使用 initdb 自带 `postgres` 维护库（zonky 无 psql/createdb，不另建库；平台对象全部在 `platform` 与 `app_%` schema 内）。
authenticator 角色由 appdock 启动迁移幂等创建（LOGIN NOINHERIT，trust 免密），PostgREST 在 appdock 之后启动。
