import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import {
  buildQuery,
  fetchDevToken,
  from,
  getSession,
  initPlatform,
  PlatformError,
  request,
  resetPlatform,
} from "./platform"

beforeEach(() => resetPlatform())
afterEach(() => {
  resetPlatform()
  vi.unstubAllGlobals()
})

describe("buildQuery（结构化 filter → PostgREST 查询串）", () => {
  it("渲染 eq/gte/like 并 URL 编码值", () => {
    const q = buildQuery({
      filter: [
        { col: "name", op: "eq", value: "螺丝 M6" },
        { col: "qty", op: "gte", value: 10 },
        { col: "title", op: "like", value: "* urgent *" },
      ],
      order: "created_at.desc",
      limit: 20,
      offset: 0,
      select: "id,name",
    })
    expect(q).toContain("select=id%2Cname")
    expect(q).toContain(`name=eq.${encodeURIComponent("螺丝 M6")}`)
    expect(q).toContain("qty=gte.10")
    expect(q).toContain(`title=like.${encodeURIComponent("* urgent *")}`)
    expect(q).toContain("order=created_at.desc")
    expect(q).toContain("limit=20")
    expect(q).toContain("offset=0")
  })

  it("渲染 in 与 is", () => {
    const q = buildQuery({
      filter: [
        { col: "id", op: "in", value: [1, 2, 3] },
        { col: "deleted_at", op: "is", value: null },
      ],
    })
    expect(q).toContain("id=in.(%221%22%2C%222%22%2C%223%22)")
    expect(q).toContain("deleted_at=is.null")
  })

  it("拒绝非法列名/非法值形态", () => {
    expect(() => buildQuery({ filter: [{ col: "id;drop", op: "eq", value: 1 }] })).toThrow(PlatformError)
    expect(() => buildQuery({ filter: [{ col: "id", op: "in", value: [] }] })).toThrow(/非空数组/)
    expect(() => buildQuery({ filter: [{ col: "x", op: "is", value: "abc" }] })).toThrow(/null\/true\/false/)
    expect(() => buildQuery({ filter: [{ col: "x", op: "eq", value: null }] })).toThrow(/标量/)
  })
})

describe("request 与 from（鉴权头/错误/CRUD 约束）", () => {
  it("未初始化拒绝", async () => {
    await expect(request("/todos")).rejects.toThrow(/未初始化/)
  })

  it("携带 Bearer 与 app_<slug> Profile 头；204 返回 undefined", async () => {
    await initPlatform({ token: "jwt-x", slug: "demo-app" })
    const fetchMock = vi.fn(async () => new Response(null, { status: 204 }))
    vi.stubGlobal("fetch", fetchMock)
    const out = await request("/todos", { method: "DELETE" })
    expect(out).toBeUndefined()
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe("/rest/todos")
    const headers = init.headers as Record<string, string>
    expect(headers.Authorization).toBe("Bearer jwt-x")
    expect(headers["Accept-Profile"]).toBe("app_demo-app")
    expect(headers["Content-Profile"]).toBe("app_demo-app")
  })

  it("解析 PostgREST 错误体为 PlatformError", async () => {
    await initPlatform({ token: "jwt-x", slug: "demo-app" })
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(JSON.stringify({ code: "42501", message: "permission denied" }), { status: 403 })),
    )
    await expect(request("/todos")).rejects.toMatchObject({ status: 403, code: "42501", message: "permission denied" })
  })

  it("insert 带 Prefer；update/delete 强制非空 filter", async () => {
    await initPlatform({ token: "jwt-x", slug: "demo-app" })
    const fetchMock = vi.fn(async () => new Response(JSON.stringify([{ id: 1 }]), { status: 200 }))
    vi.stubGlobal("fetch", fetchMock)
    await from("todos").insert([{ title: "a", done: false }])
    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect((init.headers as Record<string, string>).Prefer).toBe("return=representation")
    expect(init.method).toBe("POST")

    expect(() => from("todos").update({ done: true }, [])).toThrow(/非空 filter/)
    expect(() => from("todos").delete([])).toThrow(/非空 filter/)
    expect(() => from("bad;table")).toThrow(/非法表名/)

    await from("todos").update({ done: true }, [{ col: "id", op: "eq", value: 1 }])
    const [url2, init2] = fetchMock.mock.calls[1] as unknown as [string, RequestInit]
    expect(url2).toBe("/rest/todos?id=eq.1")
    expect(init2.method).toBe("PATCH")
    await from("todos").delete([{ col: "id", op: "eq", value: 1 }])
    const [, init3] = fetchMock.mock.calls[2] as unknown as [string, RequestInit]
    expect(init3.method).toBe("DELETE")
  })
})

describe("initPlatform（iframe 握手）与 fetchDevToken", () => {
  it("开发模式直接注入会话", async () => {
    const s = await initPlatform({ token: "dev-token", slug: "demo-app" })
    expect(s.slug).toBe("demo-app")
    expect(s.restBase).toBe("/rest")
  })

  it("postMessage 握手：ready 上报父窗口，token 消息 resolve 会话并支持刷新", async () => {
    const postSpy = vi.fn()
    vi.stubGlobal("parent", { postMessage: postSpy } as unknown as Window)
    const p = initPlatform()
    expect(postSpy).toHaveBeenCalledWith({ type: "appdock:ready" }, "*")
    window.dispatchEvent(
      new MessageEvent("message", { data: { type: "appdock:token", token: "jwt-iframe", slug: "demo-app" } }),
    )
    const s = await p
    expect(s.token).toBe("jwt-iframe")
    expect(getSession()?.slug).toBe("demo-app")
    // 门户刷新 token：再次推送即更新
    window.dispatchEvent(
      new MessageEvent("message", { data: { type: "appdock:token", token: "jwt-2", slug: "demo-app" } }),
    )
    expect(getSession()?.token).toBe("jwt-2")
  })

  it("fetchDevToken 经 /api 换发并解析错误", async () => {
    const fetchMock = vi.fn(
      async () => new Response(JSON.stringify({ token: "data-jwt", expires_in: 3600 }), { status: 200 }),
    )
    vi.stubGlobal("fetch", fetchMock)
    const token = await fetchDevToken("demo-app", "portal-jwt")
    expect(token).toBe("data-jwt")
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe("/api/apps/demo-app/token")
    expect((init.headers as Record<string, string>).Authorization).toBe("Bearer portal-jwt")

    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        new Response(JSON.stringify({ error: { code: "NOT_FOUND", message: "应用不存在" } }), { status: 404 }),
      ),
    )
    await expect(fetchDevToken("nope", "portal-jwt")).rejects.toMatchObject({ status: 404, message: "应用不存在" })
  })
})
