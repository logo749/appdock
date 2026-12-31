# Contract: 数据管理网页 API（002-data-browser）

**Base**: 门户同源 `/api/data/*` | **鉴权**: 门户会话 `Authorization: Bearer <session-jwt>`（与 M1 管理面一致，见 001 contracts/rest-api.md 的会话契约）
**门禁**: 除 apps 清单外，全部端点先过 `apps.Service.RequireManage`（应用创建者或 admin）；member 非负责人一律 403。
**错误格式**: `{"error":{"code","message"}}`（M1 统一契约）。

## 通用错误

| HTTP | code | 场景 |
|---|---|---|
| 401 | UNAUTHENTICATED | 无/失效会话（禁用、强制改密位同 M1 RequireAuth） |
| 403 | FORBIDDEN_APP | 非负责人且非 admin 访问该应用数据 |
| 404 | NOT_FOUND | 应用/表/记录不存在 |
| 400 | VALIDATION | 参数非法（message 可操作） |
| 500 | INTERNAL | PostgREST 不可达/响应解析失败等 |

## GET /api/data/apps

可管理应用清单。owner → 本人全部应用（含 draft/unpublished）；admin → 全部应用。无分页（规模 ≤100 应用）。

**200**:
```json
{"items":[{"slug":"todo-app","display_name":"待办清单","status":"published","owner_name":"devli"}]}
```

## GET /api/data/{slug}/tables

表清单 + 每表记录数（PostgREST `count=exact` 实时计数，不缓存）。

**200**:
```json
{"items":[{"table":"todos","rows":4}]}
```

## GET /api/data/{slug}/tables/{table}/schema

列结构（平台建模镜像，与 MCP describe_table 同源）。

**200**:
```json
{"columns":[{"name":"id","type":"bigint","nullable":false,"default":null,"unique":true},
            {"name":"title","type":"text","nullable":false,"default":null,"unique":false}]}
```
`default` 为字符串或 null；`unique` 含主键。

## GET /api/data/{slug}/tables/{table}/records

分页浏览 + 单列过滤。排序固定 `id.desc`。

| 参数 | 约束 | 默认 |
|---|---|---|
| limit | 枚举 20/50/100 | 20 |
| offset | 整数 ≥0 | 0 |
| filter_col | 列名正则 `^[a-z][a-z0-9_]{0,62}$`，须存在于该表 | — |
| filter_op | `eq` 或 `like` | — |
| filter_value | 字符串；三个过滤参数同缺同现 | — |

过滤语义：
- `like`：仅 text 列，包含匹配（渲染 `like.*<value>*`，值经 URL 编码）。
- `eq`：text/int/bigint/numeric/bool/date/timestamptz/uuid 列；bool 值须 `true|false`，int/bigint 须整数，numeric 须数值；其余按字符串透传由 PostgREST 校验。jsonb 列不支持过滤（VALIDATION）。
- 过滤与分页可组合；total 为过滤后总数。

**200**:
```json
{"rows":[{"id":4,"title":"…","done":false,"created_at":"2026-12-31T07:21:54Z"}],
 "total":4,"limit":20,"offset":0}
```

## DELETE /api/data/{slug}/tables/{table}/records/{id}

按主键删除单行。`id` 须为正整数（路径段）。不接受任何 filter/批量形态。

- **200**: `{"affected":1}`；写审计 `data.delete`（object=`table/<slug>/<table>`，detail 含 id/app/table，成功）。
- **404**: `{"error":{"code":"NOT_FOUND","message":"记录不存在"}}`；审计记失败（原因 not_found）。
- 越权/参数非法同样写失败审计（action=data.delete，detail 带原因）；浏览类端点不产生审计。

## 审计事件

| action | object | detail |
|---|---|---|
| data.delete | table/\<slug\>/\<table\> | `{"id":<id>,"app":"<slug>","table":"<table>"}`；失败追加 `"reason":"…"` |

审计页 action 下拉新增选项：`data.delete`（显示名"数据删除"）。
