-- 0002: 契约修订（B11/T016）——PostgREST 暴露全部已注册应用 schema（原仅 published）。
-- 原因：US2 要求开发期（draft）本地预览 CRUD 与 MCP 数据工具可用，原 published-only 暴露使 draft 数据面不可达。
-- 安全不变：暴露≠授权——匿名请求被拒（未配 db-anon-role）；访问须持 role=app_<slug> 的签名 JWT，
-- 而数据 token 签发有门禁（published 全员；draft/unpublished 仅 owner/admin），跨应用仍由 GRANT 硬隔离。
CREATE OR REPLACE FUNCTION platform.postgrest_pre_config() RETURNS void
LANGUAGE sql SECURITY DEFINER AS $$
  SELECT set_config('pgrst.db_schemas',
    COALESCE((SELECT string_agg('app_' || slug, ',' ORDER BY slug)
              FROM platform.apps), 'platform_empty'), true);
$$;
