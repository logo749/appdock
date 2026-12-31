// 管理面 API 客户端：会话存储、统一错误解析、401 统一跳登录（契约 rest-api.md）。
export interface Me {
  id: number
  username: string
  role: "admin" | "member"
  must_change_password: boolean
}

export interface User {
  id: number
  username: string
  role: "admin" | "member"
  disabled: boolean
  must_change_password: boolean
  created_at: string
}

export interface UserPage {
  items: User[]
  page: number
  page_size: number
  total: number
}

export interface ApiKey {
  id: number
  user_id: number
  name: string
  revoked_at: string | null
  last_used_at: string | null
  created_at: string
}

export interface AppSummary {
  slug: string
  display_name: string
  description: string
  icon: string
  status: "draft" | "published" | "unpublished"
  owner_id: number
  owner_name: string
  current_version: number | null
  created_at: string
  rest_base: string
  profile: string
}

export interface AppVersion {
  version: number
  semver: string
  channel: "mcp" | "web"
  created_at: string
  is_current: boolean
}

export interface PublishResult {
  version: number
  semver: string
  url: string
  published_at: string
}

export interface AuditRecord {
  id: number
  actor_id: number | null
  actor_name: string
  action: string
  object_type: string
  object_id: string
  result: "ok" | "denied" | "error"
  detail: Record<string, unknown>
  created_at: string
}

export interface AuditPage {
  items: AuditRecord[]
  page: number
  page_size: number
  total: number
}

// ---- 002 数据管理（契约 002-data-browser/contracts/data-api.md）----

export interface DataApp {
  slug: string
  display_name: string
  status: "draft" | "published" | "unpublished"
  owner_name: string
}

export interface DataTable {
  table: string
  rows: number
}

export interface DataColumn {
  name: string
  type: string
  nullable: boolean
  default: string | null
  unique: boolean
}

export interface RecordPage {
  rows: Record<string, unknown>[]
  total: number
  limit: number
  offset: number
}

/** 单列过滤：三参数同缺同现；like 仅 text 列（包含匹配）。 */
export interface RecordFilter {
  col: string
  op: "eq" | "like"
  value: string
}

/** 统一错误：后端 {"error":{code,message}}。 */
export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
  ) {
    super(message)
    this.name = "ApiError"
  }
}

const TOKEN_KEY = "appdock_token"

export function getToken(): string | null {
  return localStorage.getItem(TOKEN_KEY)
}
export function setToken(token: string) {
  localStorage.setItem(TOKEN_KEY, token)
}
export function clearToken() {
  localStorage.removeItem(TOKEN_KEY)
}

/** 401 统一跳登录（整页跳转，清空内存态）。 */
export function redirectToLogin() {
  if (window.location.pathname !== "/login") {
    window.location.assign("/login")
  }
}

// 登录/改密接口的 401 属于业务失败（错密），不触发全局跳登录；
// 会话过期由 me 查询与其余接口的 401 兜底。
const NO_REDIRECT_PATHS = new Set(["/api/login", "/api/change-password"])

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {}
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`
  if (body !== undefined) headers["Content-Type"] = "application/json"

  const resp = await fetch(path, {
    method,
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  if (resp.status === 401 && !NO_REDIRECT_PATHS.has(path)) {
    clearToken()
    redirectToLogin()
  }
  const data: unknown = await resp.json().catch(() => null)
  if (!resp.ok) {
    const err = (data as { error?: { code?: string; message?: string } } | null)?.error
    throw new ApiError(resp.status, err?.code ?? "UNKNOWN", err?.message ?? `请求失败（HTTP ${resp.status}）`)
  }
  return data as T
}

export const api = {
  login: (username: string, password: string) =>
    request<{ token: string; must_change_password: boolean }>("POST", "/api/login", { username, password }),
  me: () => request<Me>("GET", "/api/me"),
  changePassword: (old_password: string, new_password: string) =>
    request<{ ok: boolean }>("POST", "/api/change-password", { old_password, new_password }),
  listUsers: (page = 1) => request<UserPage>("GET", `/api/users?page=${page}`),
  createUser: (input: { username: string; role: "admin" | "member"; initial_password: string }) =>
    request<User>("POST", "/api/users", input),
  resetPassword: (id: number, new_password: string) =>
    request<{ ok: boolean }>("POST", `/api/users/${id}/reset-password`, { new_password }),
  setDisabled: (id: number, disabled: boolean) =>
    request<{ ok: boolean }>("POST", `/api/users/${id}/${disabled ? "disable" : "enable"}`),
  listKeys: () => request<{ keys: ApiKey[] }>("GET", "/api/keys"),
  createKey: (name: string) => request<{ id: number; name: string; key: string }>("POST", "/api/keys", { name }),
  revokeKey: (id: number) => request<{ ok: boolean }>("DELETE", `/api/keys/${id}`),
  /** 应用列表：已上架全员 + 本人 draft/unpublished（契约 GET /api/apps）。 */
  listApps: () => request<{ apps: AppSummary[] }>("GET", "/api/apps"),
  getApp: (slug: string) => request<AppSummary>("GET", `/api/apps/${slug}`),
  /** 版本历史（owner/admin）。 */
  listVersions: (slug: string) => request<{ versions: AppVersion[] }>("GET", `/api/apps/${slug}/versions`),
  /** 回滚到保留版本（owner/admin，T026）：软链原子切换，秒级生效。 */
  rollbackApp: (slug: string, version: number) =>
    request<{ current_version: number }>("POST", `/api/apps/${slug}/rollback`, { version }),
  /** 下架（owner/admin，T027）：门户隐藏，数据保留。 */
  unpublishApp: (slug: string) => request<AppSummary>("POST", `/api/apps/${slug}/unpublish`),
  /** 重新上架（owner/admin，T027）。 */
  republishApp: (slug: string) => request<AppSummary>("POST", `/api/apps/${slug}/publish`),
  /** 审计查询（admin，T027）：action 精确匹配、actor 按用户名、page 从 1 起。 */
  listAudit: (params: { action?: string; actor?: string; page?: number } = {}) => {
    const q = new URLSearchParams()
    if (params.action) q.set("action", params.action)
    if (params.actor) q.set("actor", params.actor)
    if (params.page && params.page > 1) q.set("page", String(params.page))
    const qs = q.toString()
    return request<AuditPage>("GET", `/api/audit${qs ? `?${qs}` : ""}`)
  },
  /** 换发应用数据 token（published 全员；draft/unpublished 仅 owner/admin）。iframe 握手注入，不经 URL。 */
  getAppToken: (slug: string) => request<{ token: string; expires_in: number }>("POST", `/api/apps/${slug}/token`),
  /** 网页通道发布：multipart(file+app)，同步校验→落位→发布（与 MCP publish_app 同 Service）。 */
  uploadApp: async (slug: string, file: File): Promise<PublishResult> => {
    const token = getToken()
    const form = new FormData()
    form.append("app", slug)
    form.append("file", file)
    const resp = await fetch("/api/uploads", {
      method: "POST",
      headers: token ? { Authorization: `Bearer ${token}` } : {},
      body: form,
    })
    if (resp.status === 401) {
      clearToken()
      redirectToLogin()
    }
    const data: unknown = await resp.json().catch(() => null)
    if (!resp.ok) {
      const err = (data as { error?: { code?: string; message?: string } } | null)?.error
      throw new ApiError(resp.status, err?.code ?? "UNKNOWN", err?.message ?? `发布失败（HTTP ${resp.status}）`)
    }
    return data as PublishResult
  },
  /** 下载接入包 zip（含新签发 key，旧 key 轮换失效）；带会话头取 blob 触发下载。 */
  downloadSkillpack: async () => {
    const token = getToken()
    const resp = await fetch("/api/skillpack", {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    })
    if (resp.status === 401) {
      clearToken()
      redirectToLogin()
    }
    if (!resp.ok) {
      const data: unknown = await resp.json().catch(() => null)
      const err = (data as { error?: { code?: string; message?: string } } | null)?.error
      throw new ApiError(resp.status, err?.code ?? "UNKNOWN", err?.message ?? `下载失败（HTTP ${resp.status}）`)
    }
    const blob = await resp.blob()
    const url = URL.createObjectURL(blob)
    const a = document.createElement("a")
    a.href = url
    a.download = "appdock-skillpack.zip"
    a.click()
    URL.revokeObjectURL(url)
  },
  /** 002 可管理应用清单：owner 本人全部（含 draft/unpublished）、admin 全量。 */
  listDataApps: () => request<{ items: DataApp[] }>("GET", "/api/data/apps"),
  /** 002 表清单 + 实时记录数（owner/admin）。 */
  listDataTables: (slug: string) => request<{ items: DataTable[] }>("GET", `/api/data/${slug}/tables`),
  /** 002 列结构（与 MCP describe_table 同源）。 */
  getTableSchema: (slug: string, table: string) =>
    request<{ columns: DataColumn[] }>("GET", `/api/data/${slug}/tables/${table}/schema`),
  /** 002 分页浏览：固定 id.desc；limit 枚举 20/50/100；过滤与分页可组合，total 为过滤后总数。 */
  listRecords: (
    slug: string,
    table: string,
    params: { limit?: 20 | 50 | 100; offset?: number; filter?: RecordFilter } = {},
  ) => {
    const q = new URLSearchParams()
    if (params.limit) q.set("limit", String(params.limit))
    if (params.offset) q.set("offset", String(params.offset))
    if (params.filter) {
      q.set("filter_col", params.filter.col)
      q.set("filter_op", params.filter.op)
      q.set("filter_value", params.filter.value)
    }
    const qs = q.toString()
    return request<RecordPage>("GET", `/api/data/${slug}/tables/${table}/records${qs ? `?${qs}` : ""}`)
  },
  /** 002 单条删除（owner/admin）：404 message="记录不存在"；成功/失败均落审计 data.delete。 */
  deleteRecord: (slug: string, table: string, id: number) =>
    request<{ affected: number }>("DELETE", `/api/data/${slug}/tables/${table}/records/${id}`),
}
