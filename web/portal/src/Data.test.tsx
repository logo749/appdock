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

const ownerMe = { id: 2, username: "dev1", role: "member", must_change_password: false }
const adminMe = { id: 1, username: "admin", role: "admin", must_change_password: false }

const ok = (body: unknown) => new Response(JSON.stringify(body), { status: 200 })

const schemaBody = {
  columns: [
    { name: "id", type: "bigint", nullable: false, default: null, unique: true },
    { name: "title", type: "text", nullable: false, default: null, unique: false },
    { name: "done", type: "bool", nullable: false, default: "false", unique: false },
    { name: "created_at", type: "timestamptz", nullable: false, default: "now()", unique: false },
    { name: "note", type: "text", nullable: true, default: null, unique: false },
  ],
}

function dataFetch(me: unknown, opts?: { emptyApps?: boolean; deleteStatus?: number; longTitle?: boolean }) {
  const recordsBody = {
    rows: [
      {
        id: 2,
        title: opts?.longTitle ? "这是一条非常非常长的待办事项标题用于验证截断与展开交互超过四十个字符另外再加一些字确保超过阈值" : "评审会议",
        done: true,
        created_at: "2026-12-31T07:21:54Z",
        note: null,
      },
      { id: 1, title: "短标题", done: false, created_at: "2026-12-30T07:21:54Z", note: "备注" },
    ],
    total: 45,
    limit: 20,
    offset: 0,
  }
  return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    if (url.startsWith("/api/me")) return ok(me)
    if (url === "/api/data/apps") {
      return ok({
        items: opts?.emptyApps ? [] : [{ slug: "todo-app", display_name: "待办清单", status: "published", owner_name: "dev1" }],
      })
    }
    if (url === "/api/data/todo-app/tables") return ok({ items: [{ table: "todos", rows: 45 }] })
    if (url === "/api/data/todo-app/tables/todos/schema") return ok(schemaBody)
    if (url.startsWith("/api/data/todo-app/tables/todos/records")) {
      if (init?.method === "DELETE") {
        if (opts?.deleteStatus === 404) {
          return new Response(JSON.stringify({ error: { code: "NOT_FOUND", message: "记录不存在" } }), { status: 404 })
        }
        return ok({ affected: 1 })
      }
      return ok(recordsBody)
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

describe("数据管理页（T008/T009）", () => {
  it("owner 浏览：自动选应用/表，渲染记录、bool ✓/✗、null 灰字、分页与导航入口", async () => {
    vi.stubGlobal("fetch", dataFetch(ownerMe))
    renderApp("/data")
    expect(await screen.findByText("评审会议")).toBeInTheDocument()
    expect(screen.getByText("✓")).toBeInTheDocument()
    expect(screen.getByText("✗")).toBeInTheDocument()
    expect(screen.getByText("null")).toBeInTheDocument()
    expect(screen.getByText("共 45 条 · 第 1/3 页")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "数据管理" })).toBeInTheDocument()
    expect(screen.getByText(/列结构：id:bigint/)).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "上一页" })).toBeDisabled()
    expect(screen.getByRole("button", { name: "下一页" })).toBeEnabled()
  })

  it("单列过滤：like 仅 text 列可选，提交触发过滤查询", async () => {
    const fetchMock = dataFetch(ownerMe)
    vi.stubGlobal("fetch", fetchMock)
    renderApp("/data")
    await screen.findByText("评审会议")
    fireEvent.change(screen.getByLabelText("过滤列"), { target: { value: "id" } })
    expect(screen.queryByRole("option", { name: "包含（like）" })).not.toBeInTheDocument()
    fireEvent.change(screen.getByLabelText("过滤列"), { target: { value: "title" } })
    fireEvent.change(screen.getByLabelText("匹配方式"), { target: { value: "like" } })
    fireEvent.change(screen.getByLabelText("过滤值"), { target: { value: "评审" } })
    fireEvent.click(screen.getByRole("button", { name: "过滤" }))
    await waitFor(() => {
      expect(
        fetchMock.mock.calls.some(([u]) => {
          const s = String(u)
          return s.includes("/records?") && s.includes("filter_col=title") && s.includes("filter_op=like") && s.includes("filter_value=")
        }),
      ).toBe(true)
    })
  })

  it("翻页保持过滤；每页切换重置偏移", async () => {
    const fetchMock = dataFetch(ownerMe)
    vi.stubGlobal("fetch", fetchMock)
    renderApp("/data")
    await screen.findByText("评审会议")
    fireEvent.change(screen.getByLabelText("过滤列"), { target: { value: "title" } })
    fireEvent.change(screen.getByLabelText("过滤值"), { target: { value: "评审" } })
    fireEvent.click(screen.getByRole("button", { name: "过滤" }))
    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([u]) => String(u).includes("filter_col=title"))).toBe(true)
    })
    fireEvent.click(await screen.findByRole("button", { name: "下一页" }))
    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([u]) => String(u).includes("offset=20") && String(u).includes("filter_col=title"))).toBe(true)
    })
    fireEvent.change(await screen.findByLabelText("每页"), { target: { value: "50" } })
    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([u]) => String(u).includes("limit=50") && String(u).includes("filter_col=title") && !String(u).includes("offset="))).toBe(true)
    })
  })

  it("两步删除：取消零请求；确认后 DELETE 并提示成功", async () => {
    const fetchMock = dataFetch(ownerMe)
    vi.stubGlobal("fetch", fetchMock)
    renderApp("/data")
    await screen.findByText("评审会议")
    fireEvent.click(screen.getAllByRole("button", { name: "删除" })[0])
    expect(screen.getByRole("button", { name: "确认删除" })).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "取消" }))
    expect(fetchMock.mock.calls.some(([, init]) => (init as RequestInit | undefined)?.method === "DELETE")).toBe(false)
    fireEvent.click(screen.getAllByRole("button", { name: "删除" })[0])
    fireEvent.click(screen.getByRole("button", { name: "确认删除" }))
    await waitFor(() => {
      expect(
        fetchMock.mock.calls.some(([u, init]) => String(u) === "/api/data/todo-app/tables/todos/records/2" && (init as RequestInit)?.method === "DELETE"),
      ).toBe(true)
    })
    expect(await screen.findByText("已删除记录 #2")).toBeInTheDocument()
  })

  it("删除 404：提示记录不存在并刷新", async () => {
    const fetchMock = dataFetch(ownerMe, { deleteStatus: 404 })
    vi.stubGlobal("fetch", fetchMock)
    renderApp("/data")
    await screen.findByText("评审会议")
    fireEvent.click(screen.getAllByRole("button", { name: "删除" })[0])
    fireEvent.click(screen.getByRole("button", { name: "确认删除" }))
    expect(await screen.findByText("记录不存在")).toBeInTheDocument()
  })

  it("member 无可管理应用：空态且导航无入口；admin 始终可见入口", async () => {
    vi.stubGlobal("fetch", dataFetch(ownerMe, { emptyApps: true }))
    renderApp("/data")
    expect(await screen.findByText("暂无可管理的应用（仅应用负责人或管理员可管理数据）。")).toBeInTheDocument()
    expect(screen.queryByRole("link", { name: "数据管理" })).not.toBeInTheDocument()
  })

  it("长值截断可展开/收起", async () => {
    vi.stubGlobal("fetch", dataFetch(ownerMe, { longTitle: true }))
    renderApp("/data")
    const expand = await screen.findByRole("button", { name: "展开" })
    fireEvent.click(expand)
    expect(await screen.findByRole("button", { name: "收起" })).toBeInTheDocument()
    expect(screen.getByText(/这是一条非常非常长的待办事项标题用于验证截断与展开交互超过四十个字符另外再加一些字确保超过阈值/)).toBeInTheDocument()
  })

  it("admin 导航可见数据管理入口", async () => {
    vi.stubGlobal("fetch", dataFetch(adminMe))
    renderApp("/data")
    expect(await screen.findByRole("link", { name: "数据管理" })).toBeInTheDocument()
  })
})
