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

const adminMe = { id: 1, username: "admin", role: "admin", must_change_password: false }
const memberMe = { id: 2, username: "dev1", role: "member", must_change_password: false }

const auditBody = {
  items: [
    {
      id: 25,
      actor_id: 2,
      actor_name: "alice",
      action: "app.publish",
      object_type: "app",
      object_id: "shop-app",
      result: "ok",
      detail: { version: 2 },
      created_at: "2026-12-31T12:00:00Z",
    },
    {
      id: 24,
      actor_id: null,
      actor_name: "",
      action: "auth.login",
      object_type: "user",
      object_id: "ghost",
      result: "denied",
      detail: {},
      created_at: "2026-12-31T11:59:00Z",
    },
  ],
  page: 1,
  page_size: 20,
  total: 25,
}

function auditFetch(me: unknown, opts?: { auditStatus?: number }) {
  return vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input)
    if (url.startsWith("/api/me")) return new Response(JSON.stringify(me), { status: 200 })
    if (url.startsWith("/api/audit")) {
      if (opts?.auditStatus === 403) {
        return new Response(JSON.stringify({ error: { code: "FORBIDDEN", message: "需要管理员权限" } }), { status: 403 })
      }
      return new Response(JSON.stringify(auditBody), { status: 200 })
    }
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

describe("审计日志页（T027）", () => {
  it("admin 可见导航与记录表：操作人/操作/结果徽章/分页", async () => {
    vi.stubGlobal("fetch", auditFetch(adminMe))
    renderApp("/audit")
    expect(await screen.findByRole("link", { name: "审计日志" })).toBeInTheDocument()
    expect(await screen.findByText("alice")).toBeInTheDocument()
    expect(screen.getByText("app.publish")).toBeInTheDocument()
    expect(screen.getByText("app/shop-app")).toBeInTheDocument()
    expect(screen.getByText("成功")).toBeInTheDocument()
    expect(screen.getByText("拒绝")).toBeInTheDocument()
    expect(screen.getByText("（匿名）")).toBeInTheDocument()
    expect(screen.getByText("共 25 条 · 第 1/2 页")).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "上一页" })).toBeDisabled()
    expect(screen.getByRole("button", { name: "下一页" })).toBeEnabled()
  })

  it("下一页触发 page=2 查询", async () => {
    const fetchMock = auditFetch(adminMe)
    vi.stubGlobal("fetch", fetchMock)
    renderApp("/audit")
    await screen.findByText("alice")
    fireEvent.click(screen.getByRole("button", { name: "下一页" }))
    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([u]) => String(u).includes("/api/audit?page=2"))).toBe(true)
    })
  })

  it("操作类型过滤触发 action 查询", async () => {
    const fetchMock = auditFetch(adminMe)
    vi.stubGlobal("fetch", fetchMock)
    renderApp("/audit")
    await screen.findByText("alice")
    fireEvent.change(screen.getByLabelText("操作类型"), { target: { value: "app.publish" } })
    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([u]) => String(u).includes("action=app.publish"))).toBe(true)
    })
  })

  it("操作人筛选触发 actor 查询", async () => {
    const fetchMock = auditFetch(adminMe)
    vi.stubGlobal("fetch", fetchMock)
    renderApp("/audit")
    await screen.findByText("alice")
    fireEvent.change(screen.getByLabelText("操作人"), { target: { value: "alice" } })
    fireEvent.click(screen.getByRole("button", { name: "筛选" }))
    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([u]) => String(u).includes("actor=alice"))).toBe(true)
    })
  })

  it("member 访问展示权限错误且导航无审计入口", async () => {
    vi.stubGlobal("fetch", auditFetch(memberMe, { auditStatus: 403 }))
    renderApp("/audit")
    expect(await screen.findByText("审计查询失败（需要管理员权限）。")).toBeInTheDocument()
    expect(screen.queryByRole("link", { name: "审计日志" })).not.toBeInTheDocument()
  })

  it("002：action 下拉含数据删除选项，选中触发 data.delete 查询", async () => {
    const fetchMock = auditFetch(adminMe)
    vi.stubGlobal("fetch", fetchMock)
    renderApp("/audit")
    await screen.findByText("alice")
    expect(screen.getByRole("option", { name: "数据删除（data.delete）" })).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText("操作类型"), { target: { value: "data.delete" } })
    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([u]) => String(u).includes("action=data.delete"))).toBe(true)
    })
  })
})
