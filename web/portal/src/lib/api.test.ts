import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { ApiError, api, clearToken, getToken, setToken } from "./api"

function jsonResponse(status: number, body: unknown) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })
}

beforeEach(() => {
  clearToken()
})
afterEach(() => {
  vi.unstubAllGlobals()
})

describe("api 客户端（T012）", () => {
  it("携带 Bearer 会话并解析成功响应", async () => {
    setToken("jwt-abc")
    const fetchMock = vi.fn(async () => jsonResponse(200, { id: 1, username: "admin", role: "admin", must_change_password: false }))
    vi.stubGlobal("fetch", fetchMock)
    const me = await api.me()
    expect(me.username).toBe("admin")
    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect((init.headers as Record<string, string>).Authorization).toBe("Bearer jwt-abc")
  })

  it("统一错误格式解析为 ApiError（code/message/status）", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(409, { error: { code: "CONFLICT", message: "用户名已存在" } })))
    await expect(api.createUser({ username: "alice", role: "member", initial_password: "long-enough-pw" })).rejects.toMatchObject({
      name: "ApiError",
      status: 409,
      code: "CONFLICT",
      message: "用户名已存在",
    })
  })

  it("普通接口 401：清会话并统一跳登录", async () => {
    setToken("expired-jwt")
    const assign = vi.fn()
    vi.stubGlobal("location", { ...window.location, pathname: "/users", assign })
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(401, { error: { code: "UNAUTHENTICATED", message: "token 无效或已过期" } })))
    await expect(api.listUsers()).rejects.toBeInstanceOf(ApiError)
    expect(getToken()).toBeNull()
    expect(assign).toHaveBeenCalledWith("/login")
  })

  it("登录接口 401 属业务失败：不清会话不跳转", async () => {
    const assign = vi.fn()
    vi.stubGlobal("location", { ...window.location, pathname: "/login", assign })
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(401, { error: { code: "UNAUTHENTICATED", message: "用户名或密码错误" } })))
    await expect(api.login("admin", "bad")).rejects.toMatchObject({ status: 401, message: "用户名或密码错误" })
    expect(assign).not.toHaveBeenCalled()
  })
})
