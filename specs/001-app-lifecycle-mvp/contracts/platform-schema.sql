# Contract: platform schema DDL（0001_init.sql 蓝本）
-- 说明：平台元数据全部在 platform schema；应用数据在 app_<slug> schema（由建模引擎动态创建，不在本迁移内）。
-- 角色约定：appdock_admin（平台管理连接，本迁移执行者）；authenticator（PostgREST 登录角色，NOLOGIN 继承由 SET ROLE 切换）；
--          app_<slug>（每应用 NOLOGIN 角色，建模引擎创建）。authenticator 与初始管理员由 install.sh 创建。

CREATE SCHEMA IF NOT EXISTS platform;

-- 用户（FR-001/002）
CREATE TABLE platform.users (
  id                   BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  username             TEXT NOT NULL UNIQUE CHECK (username ~ '^[a-z0-9_.-]{2,32}$'),
  password_hash        TEXT NOT NULL,
  role                 TEXT NOT NULL CHECK (role IN ('admin','member')),
  disabled             BOOLEAN NOT NULL DEFAULT FALSE,
  must_change_password BOOLEAN NOT NULL DEFAULT TRUE,
  created_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- MCP API Key（FR-003/004）：明文仅下发一次，库存 SHA-256
CREATE TABLE platform.api_keys (
  id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id      BIGINT NOT NULL REFERENCES platform.users(id),
  name         TEXT NOT NULL,
  key_hash     TEXT NOT NULL UNIQUE,
  revoked_at   TIMESTAMPTZ,
  last_used_at TIMESTAMPTZ,
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 应用注册表（FR-005/010）
CREATE TABLE platform.apps (
  id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  slug            TEXT NOT NULL UNIQUE CHECK (slug ~ '^[a-z][a-z0-9-]{1,39}$'),
  display_name    TEXT NOT NULL CHECK (char_length(display_name) BETWEEN 1 AND 40),
  description     TEXT NOT NULL DEFAULT '' CHECK (char_length(description) <= 200),
  icon            TEXT NOT NULL DEFAULT '',
  owner_id        BIGINT NOT NULL REFERENCES platform.users(id),
  status          TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published','unpublished')),
  current_version INT,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 版本（FR-008/009）：version 为每应用递增整数；semver 来自 manifest
CREATE TABLE platform.app_versions (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  app_id     BIGINT NOT NULL REFERENCES platform.apps(id),
  version    INT NOT NULL,
  semver     TEXT NOT NULL,
  channel    TEXT NOT NULL CHECK (channel IN ('mcp','web')),
  manifest   JSONB NOT NULL,
  dir_path   TEXT NOT NULL,
  created_by BIGINT NOT NULL REFERENCES platform.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (app_id, version)
);

-- 建模元数据镜像（FR-006；供发布校验与 Agent 上下文，真实结构以 information_schema 为准）
CREATE TABLE platform.app_tables (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  app_id     BIGINT NOT NULL REFERENCES platform.apps(id),
  table_name TEXT NOT NULL CHECK (table_name ~ '^[a-z][a-z0-9_]{0,62}$'),
  columns    JSONB NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (app_id, table_name)
);

-- 一次性上传会话（FR-008）
CREATE TABLE platform.upload_sessions (
  id         UUID PRIMARY KEY,
  user_id    BIGINT NOT NULL REFERENCES platform.users(id),
  app_id     BIGINT NOT NULL REFERENCES platform.apps(id),
  token_hash TEXT NOT NULL UNIQUE,
  size_bytes BIGINT NOT NULL CHECK (size_bytes > 0 AND size_bytes <= 52428800),
  expires_at TIMESTAMPTZ NOT NULL,
  used_at    TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 审计（FR-011）
CREATE TABLE platform.audit_logs (
  id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  actor_id    BIGINT,
  action      TEXT NOT NULL,          -- login/user.create/user.disable/app.create/table.create/table.alter/publish/rollback/unpublish/publish.republish/key.revoke
  object_type TEXT NOT NULL,          -- user/app/table/version/key
  object_id   TEXT NOT NULL DEFAULT '',
  result      TEXT NOT NULL CHECK (result IN ('ok','denied','error')),
  detail      JSONB NOT NULL DEFAULT '{}',
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_audit_created ON platform.audit_logs (created_at DESC);
CREATE INDEX idx_versions_app ON platform.app_versions (app_id, version DESC);

-- PostgREST 动态 schema 暴露（plan D4）
-- 【B11/T016 修订（迁移 0002）】暴露全部已注册应用 schema（原仅 published）。
-- 原因：US2 要求开发期（draft）本地预览 CRUD 与 MCP 数据工具可用，published-only 暴露使 draft 数据面不可达。
-- 安全不变：暴露≠授权——匿名被拒（未配 db-anon-role）；访问须持 role=app_<slug> 的签名 JWT，
-- 数据 token 签发有门禁（published 全员；draft/unpublished 仅 owner/admin），跨应用仍由 GRANT 硬隔离。
CREATE SCHEMA IF NOT EXISTS platform_empty;
CREATE OR REPLACE FUNCTION platform.postgrest_pre_config() RETURNS void
LANGUAGE sql SECURITY DEFINER AS $$
  SELECT set_config('pgrst.db_schemas',
    COALESCE((SELECT string_agg('app_' || slug, ',' ORDER BY slug)
              FROM platform.apps), 'platform_empty'), true);
$$;
-- authenticator 仅需函数执行权与占位 schema USAGE；platform 表不授予任何权限
GRANT USAGE ON SCHEMA platform TO authenticator;
GRANT EXECUTE ON FUNCTION platform.postgrest_pre_config() TO authenticator;
GRANT USAGE ON SCHEMA platform_empty TO authenticator;

-- 建模引擎供给模板（参考，非本迁移执行）：
--   CREATE ROLE app_<slug> NOLOGIN;
--   CREATE SCHEMA app_<slug> AUTHORIZATION appdock_admin;
--   GRANT USAGE ON SCHEMA app_<slug> TO app_<slug>;
--   ALTER DEFAULT PRIVILEGES FOR ROLE appdock_admin IN SCHEMA app_<slug>
--     GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO app_<slug>;
--   GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA app_<slug> TO app_<slug>;
--   NOTIFY pgrst, 'reload config'; NOTIFY pgrst, 'reload schema';
