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

describe("002 数据管理客户端（T007）", () => {
  it("listDataApps/listDataTables/getTableSchema 路径与出参", async () => {
    setToken("jwt-abc")
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse(200, { items: [{ slug: "todo-app", display_name: "待办清单", status: "published", owner_name: "devli" }] }))
      .mockResolvedValueOnce(jsonResponse(200, { items: [{ table: "todos", rows: 4 }] }))
      .mockResolvedValueOnce(jsonResponse(200, { columns: [{ name: "id", type: "bigint", nullable: false, default: null, unique: true }] }))
    vi.stubGlobal("fetch", fetchMock)
    const apps = await api.listDataApps()
    expect(apps.items[0].slug).toBe("todo-app")
    const tables = await api.listDataTables("todo-app")
    expect(tables.items[0].rows).toBe(4)
    const schema = await api.getTableSchema("todo-app", "todos")
    expect(schema.columns[0].unique).toBe(true)
    expect((fetchMock.mock.calls[0] as unknown as [string])[0]).toBe("/api/data/apps")
    expect((fetchMock.mock.calls[1] as unknown as [string])[0]).toBe("/api/data/todo-app/tables")
    expect((fetchMock.mock.calls[2] as unknown as [string])[0]).toBe("/api/data/todo-app/tables/todos/schema")
  })

  it("listRecords 默认无参数；limit/offset/filter 拼接且值 URL 编码", async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, { rows: [], total: 0, limit: 20, offset: 0 }))
    vi.stubGlobal("fetch", fetchMock)
    await api.listRecords("todo-app", "todos")
    expect((fetchMock.mock.calls[0] as unknown as [string])[0]).toBe("/api/data/todo-app/tables/todos/records")
    await api.listRecords("todo-app", "todos", { limit: 50, offset: 50, filter: { col: "title", op: "like", value: "评审 会议" } })
    const url = (fetchMock.mock.calls[1] as unknown as [string])[0]
    expect(url).toContain("limit=50")
    expect(url).toContain("offset=50")
    expect(url).toContain("filter_col=title")
    expect(url).toContain("filter_op=like")
    // URLSearchParams 按 form 编码（空格→+），Go r.URL.Query() 解码一致
    expect(url).toContain(`filter_value=${new URLSearchParams({ v: "评审 会议" }).toString().slice(2)}`)
  })

  it("deleteRecord：DELETE 方法 + 路径主键；404 解析为记录不存在", async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, { affected: 1 }))
    vi.stubGlobal("fetch", fetchMock)
    const r = await api.deleteRecord("todo-app", "todos", 7)
    expect(r.affected).toBe(1)
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe("/api/data/todo-app/tables/todos/records/7")
    expect(init.method).toBe("DELETE")
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(404, { error: { code: "NOT_FOUND", message: "记录不存在" } })))
    await expect(api.deleteRecord("todo-app", "todos", 7)).rejects.toMatchObject({ status: 404, code: "NOT_FOUND", message: "记录不存在" })
  })

  it("数据端点 403 FORBIDDEN_APP 与 401 跳登录沿用统一契约", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(403, { error: { code: "FORBIDDEN_APP", message: "无权管理该应用" } })))
    await expect(api.listDataTables("other-app")).rejects.toMatchObject({ status: 403, code: "FORBIDDEN_APP" })
    setToken("expired-jwt")
    const assign = vi.fn()
    vi.stubGlobal("location", { ...window.location, pathname: "/data", assign })
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(401, { error: { code: "UNAUTHENTICATED", message: "token 无效或已过期" } })))
    await expect(api.listDataApps()).rejects.toBeInstanceOf(ApiError)
    expect(getToken()).toBeNull()
    expect(assign).toHaveBeenCalledWith("/login")
  })
})
