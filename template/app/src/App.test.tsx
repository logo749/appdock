import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import App from "./App"
import { resetPlatform } from "@/lib/platform"

interface Todo {
  id: number
  title: string
  done: boolean
  created_at: string
}

let rows: Todo[] = []
let nextId = 1

// 有状态 fetch mock：模拟平台 /api 换发 token 与 /rest/todos CRUD（vite 代理后的同源路径）。
function mockPlatform() {
  return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? "GET"
    if (url.startsWith("/api/apps/demo-app/token")) {
      return new Response(JSON.stringify({ token: "data-jwt", expires_in: 3600 }), { status: 200 })
    }
    if (url.startsWith("/rest/todos")) {
      if (method === "POST") {
        const body = JSON.parse(String(init?.body)) as Array<{ title: string; done: boolean }>
        const created = body.map((r) => ({ id: nextId++, created_at: new Date().toISOString(), ...r }))
        rows = [...created, ...rows]
        return new Response(JSON.stringify(created), { status: 201 })
      }
      if (method === "PATCH") {
        const id = Number(new URL(url, "http://x").searchParams.get("id")?.replace("eq.", ""))
        const patch = JSON.parse(String(init?.body)) as Partial<Todo>
        rows = rows.map((r) => (r.id === id ? { ...r, ...patch } : r))
        return new Response(JSON.stringify(rows.filter((r) => r.id === id)), { status: 200 })
      }
      if (method === "DELETE") {
        const id = Number(new URL(url, "http://x").searchParams.get("id")?.replace("eq.", ""))
        const removed = rows.filter((r) => r.id === id)
        rows = rows.filter((r) => r.id !== id)
        return new Response(JSON.stringify(removed), { status: 200 })
      }
      return new Response(JSON.stringify(rows), { status: 200 })
    }
    return new Response("{}", { status: 404 })
  })
}

beforeEach(() => {
  resetPlatform()
  rows = [
    { id: 1, title: "写周报", done: false, created_at: "2026-12-31T10:00:00Z" },
    { id: 2, title: "修 bug", done: true, created_at: "2026-12-31T09:00:00Z" },
  ]
  nextId = 3
  localStorage.setItem("appdock_dev_token", "portal-jwt")
  vi.stubGlobal("fetch", mockPlatform())
})
afterEach(() => {
  resetPlatform()
  localStorage.clear()
  vi.unstubAllGlobals()
})

describe("示例 CRUD 页（T018）", () => {
  it("dev 模式换发 token 并渲染 todos 列表", async () => {
    render(<App />)
    expect(await screen.findByText("写周报")).toBeInTheDocument()
    expect(screen.getByText("修 bug")).toBeInTheDocument()
    expect(screen.getByText("示例应用")).toBeInTheDocument()
    const checkbox = screen.getByLabelText("完成 修 bug") as HTMLInputElement
    expect(checkbox.checked).toBe(true)
  })

  it("添加待办：POST 后列表刷新", async () => {
    render(<App />)
    await screen.findByText("写周报")
    fireEvent.change(screen.getByLabelText("待办标题"), { target: { value: "评审方案" } })
    fireEvent.click(screen.getByRole("button", { name: "添加" }))
    expect(await screen.findByText("评审方案")).toBeInTheDocument()
    expect((screen.getByLabelText("待办标题") as HTMLInputElement).value).toBe("")
  })

  it("勾选完成走 PATCH；删除走 DELETE 并移除行", async () => {
    render(<App />)
    await screen.findByText("写周报")
    fireEvent.click(screen.getByLabelText("完成 写周报"))
    await waitFor(() => expect((screen.getByLabelText("完成 写周报") as HTMLInputElement).checked).toBe(true))
    fireEvent.click(screen.getAllByRole("button", { name: "删除" })[0])
    await waitFor(() => expect(screen.queryByText("写周报")).not.toBeInTheDocument())
    expect(screen.getByText("修 bug")).toBeInTheDocument()
  })

  it("数据请求失败展示后端 message", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        if (url.startsWith("/api/apps/demo-app/token")) {
          return new Response(JSON.stringify({ token: "data-jwt" }), { status: 200 })
        }
        return new Response(JSON.stringify({ code: "42501", message: "permission denied for table todos" }), {
          status: 403,
        })
      }),
    )
    render(<App />)
    expect(await screen.findByText("permission denied for table todos")).toBeInTheDocument()
  })
})
