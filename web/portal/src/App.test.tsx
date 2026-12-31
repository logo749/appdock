import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import App from "./App"
import { clearToken, getToken, setToken } from "@/lib/api"

function renderApp(initial = "/") {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[initial]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  )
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

const adminMe = { id: 1, username: "admin", role: "admin", must_change_password: false }

beforeEach(() => {
  clearToken()
})
afterEach(() => {
  vi.unstubAllGlobals()
})

describe("门户会话与路由（T012）", () => {
  it("登录页渲染表单", () => {
    renderApp("/login")
    expect(screen.getByText("登录 AppDock")).toBeInTheDocument()
    expect(screen.getByLabelText("用户名")).toBeInTheDocument()
  })

  it("未登录访问主页被引导到登录页", async () => {
    renderApp("/")
    expect(await screen.findByText("登录 AppDock")).toBeInTheDocument()
  })

  it("已登录管理员看到布局/导航与用户名", async () => {
    setToken("test-token")
    vi.stubGlobal("fetch", mockFetch({ "/api/me": { body: adminMe } }))
    renderApp("/")
    expect(await screen.findByText("AppDock 应用码头")).toBeInTheDocument()
    expect(screen.getByText("用户管理")).toBeInTheDocument()
    expect(screen.getByText("admin（admin）")).toBeInTheDocument()
  })

  it("强制改密期访问主页被引导到改密页", async () => {
    setToken("test-token")
    vi.stubGlobal(
      "fetch",
      mockFetch({ "/api/me": { body: { ...adminMe, must_change_password: true } } }),
    )
    renderApp("/")
    expect(await screen.findByText("修改初始密码")).toBeInTheDocument()
  })

  it("登录成功写入会话；首登强制改密跳转改密页", async () => {
    vi.stubGlobal(
      "fetch",
      mockFetch({
        "/api/login": { body: { token: "jwt-1", must_change_password: true } },
        "/api/me": { body: { ...adminMe, must_change_password: true } },
      }),
    )
    renderApp("/login")
    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "admin" } })
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "initial-pw-123" } })
    fireEvent.click(screen.getByRole("button", { name: "登录" }))
    await waitFor(() => expect(getToken()).toBe("jwt-1"))
    expect(await screen.findByText("修改初始密码")).toBeInTheDocument()
  })

  it("登录失败展示后端明确原因（限速）", async () => {
    vi.stubGlobal(
      "fetch",
      mockFetch({
        "/api/login": { status: 429, body: { error: { code: "RATE_LIMITED", message: "尝试过于频繁，请约 1 分钟后再试" } } },
      }),
    )
    renderApp("/login")
    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "admin" } })
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "wrong-pw" } })
    fireEvent.click(screen.getByRole("button", { name: "登录" }))
    expect(await screen.findByText("尝试过于频繁，请约 1 分钟后再试")).toBeInTheDocument()
    expect(getToken()).toBeNull()
  })
})
