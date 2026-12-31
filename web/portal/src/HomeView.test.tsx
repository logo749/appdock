import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import App from "./App"
import { clearToken, setToken } from "@/lib/api"

function renderApp(initial: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[initial]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

const memberMe = { id: 2, username: "dev1", role: "member", must_change_password: false }

const appA = {
  slug: "app-a",
  display_name: "应用A",
  description: "描述A",
  icon: "",
  status: "published",
  owner_id: 2,
  owner_name: "dev1",
  current_version: 3,
  created_at: "2026-12-31T10:00:00Z",
  rest_base: "/rest",
  profile: "app_app-a",
}
const appB = { ...appA, slug: "app-b", display_name: "应用B", description: "描述B", owner_id: 3, owner_name: "dev2", current_version: 1 }

function baseFetch(opts?: { tokenFail?: boolean; detailFail?: boolean }) {
  return vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input)
    if (url.startsWith("/api/me")) return new Response(JSON.stringify(memberMe), { status: 200 })
    if (url.startsWith("/api/apps/app-a/token")) {
      if (opts?.tokenFail) {
        return new Response(JSON.stringify({ error: { code: "NOT_FOUND", message: "应用不存在：app-a" } }), { status: 404 })
      }
      return new Response(JSON.stringify({ token: "data-token-xyz", expires_in: 3600 }), { status: 200 })
    }
    if (url.startsWith("/api/apps/app-a")) {
      if (opts?.detailFail) {
        return new Response(JSON.stringify({ error: { code: "NOT_FOUND", message: "应用不存在：app-a" } }), { status: 404 })
      }
      return new Response(JSON.stringify(appA), { status: 200 })
    }
    if (url.startsWith("/api/apps")) return new Response(JSON.stringify({ apps: [appA, appB] }), { status: 200 })
    return new Response(JSON.stringify({ error: { code: "NOT_FOUND", message: "no route" } }), { status: 404 })
  })
}

beforeEach(() => {
  clearToken()
  setToken("test-token")
})
afterEach(() => {
  vi.unstubAllGlobals()
})

describe("门户主页（T024）", () => {
  it("左侧列表展示元信息（名称/负责人/版本）", async () => {
    vi.stubGlobal("fetch", baseFetch())
    renderApp("/")
    expect(await screen.findByRole("link", { name: "打开 应用A" })).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "打开 应用B" })).toBeInTheDocument()
    expect(screen.getByText("负责人：dev1")).toBeInTheDocument()
    expect(screen.getByText("v3")).toBeInTheDocument()
    expect(screen.getByText("描述A")).toBeInTheDocument()
  })

  it("搜索按名称/标识/描述过滤", async () => {
    vi.stubGlobal("fetch", baseFetch())
    renderApp("/")
    await screen.findByRole("link", { name: "打开 应用A" })
    fireEvent.change(screen.getByLabelText("搜索应用"), { target: { value: "应用B" } })
    expect(screen.queryByRole("link", { name: "打开 应用A" })).not.toBeInTheDocument()
    expect(screen.getByRole("link", { name: "打开 应用B" })).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText("搜索应用"), { target: { value: "不存在" } })
    expect(screen.getByText("无匹配应用。")).toBeInTheDocument()
  })

  it("点击应用进入门户内视图，iframe 地址不含 token", async () => {
    vi.stubGlobal("fetch", baseFetch())
    renderApp("/")
    fireEvent.click(await screen.findByRole("link", { name: "打开 应用A" }))
    const iframe = (await screen.findByTitle("应用A")) as HTMLIFrameElement
    expect(iframe.getAttribute("src")).toBe("/apps/app-a/")
    expect(iframe.getAttribute("src")).not.toContain("token")
    expect(screen.getByText("v3")).toBeInTheDocument()
    expect(screen.getByText("负责人：dev1")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "应用列表" })).toBeInTheDocument()
  })
})

describe("应用视图 token 握手（T024）", () => {
  it("应用 ready 后注入数据 token（postMessage，不经 URL）", async () => {
    vi.stubGlobal("fetch", baseFetch())
    renderApp("/view/app-a")
    const iframe = (await screen.findByTitle("应用A")) as HTMLIFrameElement
    const win = iframe.contentWindow
    expect(win).toBeTruthy()
    const spy = vi.spyOn(win!, "postMessage")
    // 模拟应用 SDK 的就绪消息（同源、来自本 iframe）
    fireEvent(
      window,
      new MessageEvent("message", {
        data: { type: "appdock:ready" },
        source: win,
        origin: window.location.origin,
      }),
    )
    await waitFor(() =>
      expect(spy).toHaveBeenCalledWith(
        { type: "appdock:token", token: "data-token-xyz", slug: "app-a", restBase: "/rest" },
        window.location.origin,
      ),
    )
  })

  it("拒绝异源 ready 消息（不注入 token）", async () => {
    let resolveToken: ((v: Response) => void) | undefined
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.startsWith("/api/me")) return new Response(JSON.stringify(memberMe), { status: 200 })
      if (url.startsWith("/api/apps/app-a/token")) {
        return new Promise<Response>((r) => {
          resolveToken = r
        })
      }
      if (url.startsWith("/api/apps/app-a")) return new Response(JSON.stringify(appA), { status: 200 })
      if (url.startsWith("/api/apps")) return new Response(JSON.stringify({ apps: [appA, appB] }), { status: 200 })
      return new Response("{}", { status: 404 })
    })
    vi.stubGlobal("fetch", fetchMock)
    renderApp("/view/app-a")
    const iframe = (await screen.findByTitle("应用A")) as HTMLIFrameElement
    const win = iframe.contentWindow!
    const spy = vi.spyOn(win, "postMessage")
    // token 未到达时的异源 ready：不得推送
    fireEvent(
      window,
      new MessageEvent("message", { data: { type: "appdock:ready" }, source: win, origin: "http://evil.example" }),
    )
    await new Promise((r) => setTimeout(r, 20))
    expect(spy).not.toHaveBeenCalled()
    // token 到达：初始推送一次
    resolveToken!(new Response(JSON.stringify({ token: "data-token-xyz", expires_in: 3600 }), { status: 200 }))
    await waitFor(() => expect(spy).toHaveBeenCalledTimes(1))
    // 再来异源 ready：仍不得重推
    fireEvent(
      window,
      new MessageEvent("message", { data: { type: "appdock:ready" }, source: win, origin: "http://evil.example" }),
    )
    await new Promise((r) => setTimeout(r, 20))
    expect(spy).toHaveBeenCalledTimes(1)
  })

  it("数据 token 换发失败展示原因", async () => {
    vi.stubGlobal("fetch", baseFetch({ tokenFail: true }))
    renderApp("/view/app-a")
    expect(await screen.findByText(/数据凭据获取失败：\[NOT_FOUND\] 应用不存在：app-a/)).toBeInTheDocument()
  })

  it("应用详情不可见展示错误并可返回", async () => {
    vi.stubGlobal("fetch", baseFetch({ detailFail: true, tokenFail: true }))
    renderApp("/view/app-a")
    expect(await screen.findByText(/无法打开应用：\[NOT_FOUND\] 应用不存在：app-a/)).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "返回应用列表" })).toBeInTheDocument()
  })
})
