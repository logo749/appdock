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
}
