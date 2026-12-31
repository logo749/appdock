// AppDock 应用数据 SDK（T018）。
// 生产模式：门户 iframe 通过 postMessage 注入数据 token（不经 URL）；门户可重复推送以刷新 token。
// 开发模式：initPlatform({ token, slug }) 显式注入（token 经 POST /api/apps/<slug>/token 换取，
// 模板 vite 已代理 /api 与 /rest 到平台，见 conventions.md）。

export interface Session {
  token: string
  slug: string
  restBase: string
}

/** 结构化过滤条件（与 MCP data 组工具同语义）；多元素 AND。 */
export interface Filter {
  col: string
  op: "eq" | "neq" | "gt" | "gte" | "lt" | "lte" | "like" | "in" | "is"
  value: string | number | boolean | null | Array<string | number>
}

export interface SelectOptions {
  select?: string
  filter?: Filter[]
  order?: string // 如 "created_at.desc"
  limit?: number
  offset?: number
}

/** 统一数据错误：保留 PostgREST 的 code/message，便于页面给出可操作提示。 */
export class PlatformError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
  ) {
    super(message)
    this.name = "PlatformError"
  }
}

interface TokenMessage {
  type: "appdock:token"
  token: string
  slug: string
  restBase?: string
}

let current: Session | null = null
const pending: Array<(s: Session) => void> = []
let listening = false

function onMessage(ev: MessageEvent) {
  const d = ev.data as Partial<TokenMessage> | null
  if (!d || d.type !== "appdock:token" || !d.token || !d.slug) return
  current = { token: d.token, slug: d.slug, restBase: d.restBase ?? "/rest" }
  pending.splice(0).forEach((resolve) => resolve(current!))
}

/** 初始化数据会话：返回的 Promise 在拿到 token 后 resolve。 */
export function initPlatform(dev?: Partial<Session>): Promise<Session> {
  if (dev?.token && dev?.slug) {
    current = { token: dev.token, slug: dev.slug, restBase: dev.restBase ?? "/rest" }
    return Promise.resolve(current)
  }
  if (current) return Promise.resolve(current)
  if (!listening) {
    window.addEventListener("message", onMessage)
    listening = true
  }
  const p = new Promise<Session>((resolve) => pending.push(resolve))
  window.parent.postMessage({ type: "appdock:ready" }, "*")
  return p
}

/** 当前会话（未初始化为 null）。 */
export function getSession(): Session | null {
  return current
}

/** 测试辅助：重置模块态。 */
export function resetPlatform() {
  current = null
  pending.splice(0)
  if (listening) {
    window.removeEventListener("message", onMessage)
    listening = false
  }
}

const COL_RE = /^[a-z][a-z0-9_]{0,62}$/

/** 结构化 filter → PostgREST 水平过滤查询串（列名白名单校验，值 URL 编码）。 */
export function buildQuery(opts: SelectOptions = {}): string {
  const parts: string[] = []
  if (opts.select) parts.push(`select=${encodeURIComponent(opts.select)}`)
  for (const f of opts.filter ?? []) {
    if (!COL_RE.test(f.col)) throw new PlatformError(0, "VALIDATION", `非法列名: ${f.col}`)
    let v: string
    if (f.op === "in") {
      if (!Array.isArray(f.value) || f.value.length === 0) {
        throw new PlatformError(0, "VALIDATION", "in 过滤的值须为非空数组")
      }
      v = `(${f.value.map((x) => `"${String(x).replace(/"/g, '\\"')}"`).join(",")})`
    } else if (f.op === "is") {
      if (f.value !== null && f.value !== true && f.value !== false) {
        throw new PlatformError(0, "VALIDATION", "is 过滤的值须为 null/true/false")
      }
      v = String(f.value)
    } else {
      if (f.value === null || Array.isArray(f.value)) {
        throw new PlatformError(0, "VALIDATION", `${f.op} 过滤的值须为标量`)
      }
      v = String(f.value)
    }
    parts.push(`${f.col}=${f.op}.${encodeURIComponent(v)}`)
  }
  if (opts.order) parts.push(`order=${encodeURIComponent(opts.order)}`)
  if (opts.limit !== undefined) parts.push(`limit=${opts.limit}`)
  if (opts.offset !== undefined) parts.push(`offset=${opts.offset}`)
  return parts.join("&")
}

/** 带鉴权与 schema 头的 REST 请求（PostgREST 通道）。Profile 固定 app_<slug>。 */
export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  if (!current) throw new PlatformError(0, "UNINITIALIZED", "platform 未初始化：请先 await initPlatform()")
  const profile = `app_${current.slug}`
  const res = await fetch(`${current.restBase}${path}`, {
    ...init,
    headers: {
      "Content-Type": "application/json",
      Authorization: `Bearer ${current.token}`,
      "Accept-Profile": profile,
      "Content-Profile": profile,
      ...(init?.headers ?? {}),
    },
  })
  if (!res.ok) {
    const data: unknown = await res.json().catch(() => null)
    const err = (data as { code?: string; message?: string } | null) ?? null
    throw new PlatformError(res.status, err?.code ?? "UNKNOWN", err?.message ?? `数据请求失败（HTTP ${res.status}）`)
  }
  return res.status === 204 ? (undefined as T) : ((await res.json()) as T)
}

function requireFilter(filter: Filter[] | undefined, action: string): Filter[] {
  if (!filter || filter.length === 0) {
    throw new PlatformError(0, "VALIDATION", `${action} 必须提供非空 filter（防全表误操作）`)
  }
  return filter
}

/** 表级 CRUD 入口。update/delete 强制非空 filter（与平台 MCP 工具同约束）。 */
export function from(table: string) {
  if (!COL_RE.test(table)) throw new PlatformError(0, "VALIDATION", `非法表名: ${table}`)
  return {
    select: (opts: SelectOptions = {}) => {
      const q = buildQuery(opts)
      return request<unknown[]>(`/${table}${q ? `?${q}` : ""}`)
    },
    insert: (rows: Record<string, unknown> | Record<string, unknown>[]) =>
      request<unknown[]>(`/${table}`, {
        method: "POST",
        body: JSON.stringify(rows),
        headers: { Prefer: "return=representation" },
      }),
    update: (patch: Record<string, unknown>, filter: Filter[]) =>
      request<unknown[]>(`/${table}?${buildQuery({ filter: requireFilter(filter, "update") })}`, {
        method: "PATCH",
        body: JSON.stringify(patch),
        headers: { Prefer: "return=representation" },
      }),
    delete: (filter: Filter[]) =>
      request<unknown[]>(`/${table}?${buildQuery({ filter: requireFilter(filter, "delete") })}`, {
        method: "DELETE",
        headers: { Prefer: "return=representation" },
      }),
  }
}

/** 本地 dev 辅助：以门户会话 JWT 换发本应用数据 token（经 vite /api 代理）。 */
export async function fetchDevToken(slug: string, portalToken: string): Promise<string> {
  const res = await fetch(`/api/apps/${slug}/token`, {
    method: "POST",
    headers: { Authorization: `Bearer ${portalToken}` },
  })
  const data: unknown = await res.json().catch(() => null)
  if (!res.ok) {
    const err = (data as { error?: { code?: string; message?: string } } | null)?.error
    throw new PlatformError(res.status, err?.code ?? "UNKNOWN", err?.message ?? `换取数据 token 失败（HTTP ${res.status}）`)
  }
  return (data as { token: string }).token
}
