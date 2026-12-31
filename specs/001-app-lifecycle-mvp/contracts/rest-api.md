# Contract: 管理面 REST API

## 通用
- Base：`/api`；认证：`Authorization: Bearer <会话JWT>`（login 签发，role=portal，有效期 12h）。
- 错误格式：`{"error":{"code","message","details?"}}`；HTTP：400/401/403/404/409/413/422/429/500。
- 401 统一 `UNAUTHENTICATED`，前端拦截跳登录（US1 场景 2 / Edge Case）。
- JWT claim 契约：`{sub:<user_id>, role:"portal"|"app_<slug>", app_id?:<slug>, exp, iat}`，HS256，密钥与 PostgREST 共享。

## 认证与账号（FR-001/002）
| 方法/路径 | 权限 | 入参 | 出参/行为 |
|---|---|---|---|
| POST /api/login | 公开 | {username, password} | {token, must_change_password}；失败限速：同用户名或 IP 5 次/分钟后 429 |
| POST /api/change-password | 登录 | {old_password, new_password(≥10)} | 清除 must_change_password；must_change 状态下其他 API 返回 403 `PASSWORD_CHANGE_REQUIRED` |
| GET /api/me | 登录 | — | {id, username, role, must_change_password} |
| GET /api/users | admin | ?page | 用户列表 |
| POST /api/users | admin | {username, role, initial_password} | 建号（must_change_password=true） |
| POST /api/users/:id/reset-password | admin | {new_password} | 重置+强制改密 |
| POST /api/users/:id/disable \| enable | admin | — | 即时生效（已签 JWT 在鉴权中间件查 disabled 位） |

## 应用与版本（FR-005/009/010）
| 方法/路径 | 权限 | 入参 | 出参/行为 |
|---|---|---|---|
| GET /api/apps | 登录 | — | 已上架应用（全员）+ 本人 draft/unpublished；含元信息与 current_version |
| POST /api/apps | 登录 | {slug, display_name, description?} | 同 MCP create_app（同 Service） |
| GET /api/apps/:slug | 登录 | — | 详情+版本摘要 |
| POST /api/apps/:slug/token | 登录；published 全员，draft/unpublished 仅 owner/admin（他人 NOT_FOUND）【B11/T016 修订：原"应用须已上架"与 US2 开发期预览矛盾】 | — | {token, expires_in:3600}；数据 token role=app_<slug>；门户 iframe 握手与开发期本地预览用 |
| GET /api/apps/:slug/versions | owner/admin | — | 版本列表 |
| POST /api/apps/:slug/rollback | owner/admin | {version} | 软链切换+审计；≤10s（SC-004） |
| POST /api/apps/:slug/unpublish \| publish | owner/admin | — | 下架隐藏/重新上架；数据保留 |

## 发布（FR-008，网页通道）
| 方法/路径 | 权限 | 入参 | 出参/行为 |
|---|---|---|---|
| POST /api/uploads | owner/admin | multipart：file(zip)+app(slug) | 同步执行 校验→落位→发布（与 MCP publish_app 同 Service）；{version, url}；413/422 带原因 |
| PUT /api/uploads/:id/raw?token= | 一次性 token | body=zip 字节 | MCP create_upload 的直传端点；token 单次有效、15min 过期、大小校验 |

## 接入包与凭据（FR-003）
| 方法/路径 | 权限 | 入参 | 出参/行为 |
|---|---|---|---|
| GET /api/skillpack | 登录 | — | zip：SKILL.md+conventions.md+template/+mcp-config.json（含新签发 key，明文仅此一次） |
| GET /api/keys | 登录 | — | 本人 key 列表（无明文） |
| POST /api/keys | 登录 | {name} | {key} 明文仅此次返回 |
| DELETE /api/keys/:id | 本人/admin | — | 吊销即时生效 |

## 审计与运维（FR-011）
| 方法/路径 | 权限 | 入参 | 出参/行为 |
|---|---|---|---|
| GET /api/audit | admin | ?action&actor&page | 分页审计 |
| GET /api/health | 公开 | — | {status, disk_usage_pct, version}；磁盘水位告警字段 |

## 非 /api 路由
- `/` 门户静态（go:embed）；`/apps/<slug>/*` 应用静态（current 软链，no-cache HTML + 长缓存指纹资源）。
- `/rest/*` → PostgREST 反代：透传 `Accept-Profile`/`Content-Profile` 与数据 token；开发机 CORS 白名单（配置项）。
- `POST /mcp`：见 mcp-tools.md。
