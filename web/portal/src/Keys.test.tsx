import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import App from "./App"
import { clearToken, setToken } from "@/lib/api"

function renderApp(initial = "/keys") {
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

const activeKey = {
  id: 5,
  user_id: 2,
  name: "opencode",
  revoked_at: null,
  last_used_at: null,
  created_at: "2026-12-31T10:00:00Z",
}

function mockFetch(routes: Record<string, { status?: number; body: unknown }>) {
  return vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input)
    const key = Object.keys(routes).find((k) => url.startsWith(k))
    const r = key ? routes[key] : { status: 404, body: { error: { code: "NOT_FOUND", message: "no route" } } }
    return new Response(JSON.stringify(r.body), {
      status: r.status ?? 200,
      headers: { "Content-Type": "application/json" },
    })
  })
}

beforeEach(() => {
  clearToken()
  setToken("test-token")
})
afterEach(() => {
  vi.unstubAllGlobals()
})

describe("接入凭据页（T017）", () => {
  it("渲染接入包下载与 key 列表", async () => {
    vi.stubGlobal(
      "fetch",
      mockFetch({
        "/api/me": { body: memberMe },
        "/api/keys": { body: { keys: [activeKey] } },
      }),
    )
    renderApp()
    expect(await screen.findByText("开发接入包")).toBeInTheDocument()
    expect(screen.getByText("下载接入包（zip）")).toBeInTheDocument()
    expect(await screen.findByText("有效")).toBeInTheDocument()
    // 导航含接入凭据入口
    expect(screen.getByRole("link", { name: "接入凭据" })).toBeInTheDocument()
  })

  it("生成 key 后明文仅显示一次并可关闭", async () => {
    // 列表查询与签发同路径：按方法区分（POST 返回明文，GET 返回列表）
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.startsWith("/api/me")) {
        return new Response(JSON.stringify(memberMe), { status: 200 })
      }
      if (url.startsWith("/api/keys") && init?.method === "POST") {
        return new Response(JSON.stringify({ id: 6, name: "opencode", key: "adk_plain-text-key-0123456789" }), {
          status: 201,
        })
      }
      if (url.startsWith("/api/keys")) {
        return new Response(JSON.stringify({ keys: [activeKey] }), { status: 200 })
      }
      return new Response("{}", { status: 404 })
    })
    vi.stubGlobal("fetch", fetchMock)
    renderApp()
    await screen.findByText("我的 Key")
    fireEvent.click(screen.getByRole("button", { name: "生成" }))
    expect(await screen.findByText("adk_plain-text-key-0123456789")).toBeInTheDocument()
    expect(screen.getByText("新 key（仅此一次显示）：")).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "我已保存，关闭" }))
    await waitFor(() => expect(screen.queryByText("adk_plain-text-key-0123456789")).not.toBeInTheDocument())
  })

  it("吊销后状态刷新为已吊销", async () => {
    let revoked = false
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.startsWith("/api/me")) {
        return new Response(JSON.stringify(memberMe), { status: 200 })
      }
      if (url.startsWith("/api/keys/5") && init?.method === "DELETE") {
        revoked = true
        return new Response(JSON.stringify({ ok: true }), { status: 200 })
      }
      if (url.startsWith("/api/keys")) {
        const k = { ...activeKey, revoked_at: revoked ? "2026-12-31T12:00:00Z" : null }
        return new Response(JSON.stringify({ keys: [k] }), { status: 200 })
      }
      return new Response("{}", { status: 404 })
    })
    vi.stubGlobal("fetch", fetchMock)
    renderApp()
    await screen.findByText("有效")
    fireEvent.click(screen.getByRole("button", { name: "吊销" }))
    expect(await screen.findByText("已吊销")).toBeInTheDocument()
  })
})
