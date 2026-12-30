// AppDock 应用数据 SDK（骨架版，T018 完善 CRUD 与错误处理）。
// 生产模式：门户 iframe 通过 postMessage 注入数据 token（不经 URL）。
// 开发模式：initPlatform({ token, slug }) 显式注入（token 经管理 API 换取）。

export interface Session {
  token: string
  slug: string
  restBase: string
}

interface TokenMessage {
  type: "appdock:token"
  token: string
  slug: string
  restBase?: string
}

let current: Session | null = null
const pending: Array<(s: Session) => void> = []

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
  window.addEventListener("message", onMessage)
  const p = new Promise<Session>((resolve) => pending.push(resolve))
  window.parent.postMessage({ type: "appdock:ready" }, "*")
  return p
}

/** 带鉴权与 schema 头的 REST 请求（PostgREST 通道）。 */
export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  if (!current) throw new Error("platform 未初始化：请先 await initPlatform()")
  const res = await fetch(`${current.restBase}${path}`, {
    ...init,
    headers: {
      "Content-Type": "application/json",
      Authorization: `Bearer ${current.token}`,
      "Accept-Profile": current.slug,
      "Content-Profile": current.slug,
      ...(init?.headers ?? {}),
    },
  })
  if (!res.ok) {
    throw new Error(`数据请求失败: HTTP ${res.status}`)
  }
  return res.status === 204 ? (undefined as T) : ((await res.json()) as T)
}

/** 表级 CRUD 入口（T018 扩展 update/delete/filter 构造器）。 */
export function from(table: string) {
  return {
    select: (query = "") => request<unknown[]>(`/${table}${query ? `?${query}` : ""}`),
    insert: (rows: unknown) =>
      request<unknown[]>(`/${table}`, {
        method: "POST",
        body: JSON.stringify(rows),
        headers: { Prefer: "return=representation" },
      }),
  }
}
