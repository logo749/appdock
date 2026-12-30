import { describe, expect, it, vi } from "vitest"

describe("platform SDK 骨架", () => {
  it("开发模式直接注入会话", async () => {
    vi.resetModules()
    const mod = await import("./platform")
    const s = await mod.initPlatform({ token: "dev-token", slug: "demo-app" })
    expect(s.slug).toBe("demo-app")
    expect(s.restBase).toBe("/rest")
  })

  it("postMessage 握手注入 token", async () => {
    vi.resetModules()
    const mod = await import("./platform")
    const p = mod.initPlatform()
    window.dispatchEvent(
      new MessageEvent("message", {
        data: { type: "appdock:token", token: "jwt-abc", slug: "demo-app", restBase: "/rest" },
      }),
    )
    const s = await p
    expect(s.token).toBe("jwt-abc")
  })

  it("request 携带鉴权与 Profile 头", async () => {
    vi.resetModules()
    const mod = await import("./platform")
    await mod.initPlatform({ token: "jwt-abc", slug: "demo-app" })
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => [{ id: 1 }] })
    vi.stubGlobal("fetch", fetchMock)
    const rows = await mod.from("tasks").select()
    expect(rows).toEqual([{ id: 1 }])
    const init = fetchMock.mock.calls[0][1] as RequestInit
    const headers = init.headers as Record<string, string>
    expect(headers.Authorization).toBe("Bearer jwt-abc")
    expect(headers["Accept-Profile"]).toBe("demo-app")
    expect(fetchMock.mock.calls[0][0]).toBe("/rest/tasks")
    vi.unstubAllGlobals()
  })

  it("未初始化时请求报错", async () => {
    vi.resetModules()
    const mod = await import("./platform")
    await expect(mod.request("/tasks")).rejects.toThrow("未初始化")
  })
})
