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
const adminMe = { id: 1, username: "admin", role: "admin", must_change_password: false }

const myApp = {
  slug: "my-app",
  display_name: "我的应用",
  description: "",
  icon: "",
  status: "draft",
  owner_id: 2,
  current_version: null,
  created_at: "2026-12-31T10:00:00Z",
  rest_base: "/rest",
  profile: "app_my-app",
}
const otherApp = { ...myApp, slug: "other-app", display_name: "他人应用", owner_id: 3, status: "published", current_version: 1 }

const versionsBody = {
  versions: [
    { version: 2, semver: "1.1.0", channel: "mcp", created_at: "2026-12-31T11:00:00Z", is_current: true },
    { version: 1, semver: "1.0.0", channel: "web", created_at: "2026-12-31T10:30:00Z", is_current: false },
  ],
}

function baseFetch(me: unknown, upload?: { status: number; body: unknown }, rollback?: { status: number; body: unknown }) {
  return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    if (url.startsWith("/api/me")) return new Response(JSON.stringify(me), { status: 200 })
    if (url.startsWith("/api/apps/my-app/rollback") && init?.method === "POST") {
      const r = rollback ?? { status: 200, body: { current_version: 1 } }
      return new Response(JSON.stringify(r.body), { status: r.status })
    }
    if (url.startsWith("/api/apps/my-app/versions")) return new Response(JSON.stringify(versionsBody), { status: 200 })
    if (url.startsWith("/api/apps")) return new Response(JSON.stringify({ apps: [myApp, otherApp] }), { status: 200 })
    if (url.startsWith("/api/uploads") && init?.method === "POST") {
      const r = upload ?? { status: 201, body: { version: 3, semver: "1.2.0", url: "/apps/my-app/", published_at: "2026-12-31T12:00:00Z" } }
      return new Response(JSON.stringify(r.body), { status: r.status })
    }
    return new Response(JSON.stringify({ error: { code: "NOT_FOUND", message: "no route" } }), { status: 404 })
  })
}

const zipFile = () => new File(["zip-bytes"], "dist.zip", { type: "application/zip" })

beforeEach(() => {
  clearToken()
  setToken("test-token")
})
afterEach(() => {
  vi.unstubAllGlobals()
})

describe("发布应用页（T023）", () => {
  it("渲染拖拽区且成员仅见本人应用", async () => {
    vi.stubGlobal("fetch", baseFetch(memberMe))
    renderApp("/publish")
    expect(await screen.findByText("发布应用（网页通道）")).toBeInTheDocument()
    expect(screen.getByTestId("dropzone")).toBeInTheDocument()
    const select = screen.getByLabelText("目标应用") as HTMLSelectElement
    await waitFor(() => expect(select.options.length).toBe(2)) // 占位 + my-app
    expect(screen.getByRole("option", { name: "我的应用（my-app）" })).toBeInTheDocument()
    expect(screen.queryByRole("option", { name: "他人应用（other-app）" })).not.toBeInTheDocument()
    expect(screen.getByRole("link", { name: "发布应用" })).toBeInTheDocument()
  })

  it("admin 可见全部应用", async () => {
    vi.stubGlobal("fetch", baseFetch(adminMe))
    renderApp("/publish")
    await screen.findByText("发布应用（网页通道）")
    expect(await screen.findByRole("option", { name: "他人应用（other-app）" })).toBeInTheDocument()
  })

  it("拖拽非 zip 被拒并提示", async () => {
    vi.stubGlobal("fetch", baseFetch(memberMe))
    renderApp("/publish")
    const zone = await screen.findByTestId("dropzone")
    const txt = new File(["x"], "app.txt", { type: "text/plain" })
    fireEvent.drop(zone, { dataTransfer: { files: [txt] } })
    expect(await screen.findByText("仅支持 .zip 产物包")).toBeInTheDocument()
  })

  it("超过 50MB 被拒并提示", async () => {
    vi.stubGlobal("fetch", baseFetch(memberMe))
    renderApp("/publish")
    await screen.findByTestId("dropzone")
    const big = zipFile()
    Object.defineProperty(big, "size", { value: 52428801 })
    fireEvent.change(screen.getByTestId("file-input"), { target: { files: [big] } })
    expect(await screen.findByText(/发布包超限/)).toBeInTheDocument()
  })

  it("选择应用与 zip 后发布成功展示版本与访问地址", async () => {
    vi.stubGlobal("fetch", baseFetch(memberMe))
    renderApp("/publish")
    await screen.findByRole("option", { name: "我的应用（my-app）" })
    fireEvent.change(screen.getByLabelText("目标应用"), { target: { value: "my-app" } })
    fireEvent.change(screen.getByTestId("file-input"), { target: { files: [zipFile()] } })
    expect(await screen.findByText(/dist\.zip/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "发布" }))
    expect(await screen.findByText("发布成功：版本 v3（1.2.0）")).toBeInTheDocument()
    const link = screen.getByRole("link", { name: "/apps/my-app/" })
    expect(link).toHaveAttribute("href", "/apps/my-app/")
  })

  it("后端校验失败展示错误码与原因", async () => {
    vi.stubGlobal(
      "fetch",
      baseFetch(memberMe, { status: 422, body: { error: { code: "MANIFEST_APP_MISMATCH", message: "app.json name 与应用不符" } } }),
    )
    renderApp("/publish")
    await screen.findByRole("option", { name: "我的应用（my-app）" })
    fireEvent.change(screen.getByLabelText("目标应用"), { target: { value: "my-app" } })
    fireEvent.change(screen.getByTestId("file-input"), { target: { files: [zipFile()] } })
    fireEvent.click(await screen.findByRole("button", { name: "发布" }))
    expect(await screen.findByText("[MANIFEST_APP_MISMATCH] app.json name 与应用不符")).toBeInTheDocument()
  })
})

describe("版本历史页（T023）", () => {
  it("选择应用后展示版本表与当前标记", async () => {
    vi.stubGlobal("fetch", baseFetch(memberMe))
    renderApp("/versions")
    expect(await screen.findByLabelText("选择应用")).toBeInTheDocument()
    await screen.findByRole("option", { name: "我的应用（my-app）" })
    fireEvent.change(screen.getByLabelText("选择应用"), { target: { value: "my-app" } })
    expect(await screen.findByText("当前")).toBeInTheDocument()
    expect(screen.getByText("v2")).toBeInTheDocument()
    expect(screen.getByText("1.1.0")).toBeInTheDocument()
    expect(screen.getByText("Agent（MCP）")).toBeInTheDocument()
    expect(screen.getByText("网页")).toBeInTheDocument()
    expect(screen.getByText("历史")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "版本历史" })).toBeInTheDocument()
  })
})

describe("版本回滚（T026）", () => {
  async function openVersions() {
    await screen.findByRole("option", { name: "我的应用（my-app）" })
    fireEvent.change(screen.getByLabelText("选择应用"), { target: { value: "my-app" } })
    await screen.findByText("当前")
  }

  it("历史版本有回滚按钮、当前版本没有；点击后 POST 正确并提示成功", async () => {
    const fetchMock = baseFetch(memberMe)
    vi.stubGlobal("fetch", fetchMock)
    renderApp("/versions")
    await openVersions()
    expect(screen.getByRole("button", { name: "回滚到 v1" })).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "回滚到 v2" })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "回滚到 v1" }))
    expect(await screen.findByText("已回滚到 v1，刷新应用页面即可看到旧版。")).toBeInTheDocument()
    const call = fetchMock.mock.calls.find(
      ([u, i]) => String(u).startsWith("/api/apps/my-app/rollback") && (i as RequestInit)?.method === "POST",
    )
    expect(call).toBeTruthy()
    expect(JSON.parse(String((call![1] as RequestInit).body))).toEqual({ version: 1 })
  })

  it("回滚失败（版本已被 GC）展示错误码与原因", async () => {
    vi.stubGlobal(
      "fetch",
      baseFetch(memberMe, undefined, { status: 404, body: { error: { code: "NOT_FOUND", message: "版本不存在或已被 GC：1" } } }),
    )
    renderApp("/versions")
    await openVersions()
    fireEvent.click(screen.getByRole("button", { name: "回滚到 v1" }))
    expect(await screen.findByText("[NOT_FOUND] 版本不存在或已被 GC：1")).toBeInTheDocument()
  })
})

describe("下架与重新上架（T027）", () => {
  const pubApp = { ...myApp, slug: "pub-app", display_name: "已上架应用", status: "published", current_version: 2 }
  const unpubApp = { ...myApp, slug: "unpub-app", display_name: "已下架应用", status: "unpublished", current_version: 1 }

  function listingFetch() {
    return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.startsWith("/api/me")) return new Response(JSON.stringify(memberMe), { status: 200 })
      const m = url.match(/^\/api\/apps\/([\w-]+)\/(unpublish|publish)$/)
      if (m && init?.method === "POST") {
        const status = m[2] === "unpublish" ? "unpublished" : "published"
        return new Response(JSON.stringify({ ...pubApp, slug: m[1], status }), { status: 200 })
      }
      if (url.startsWith("/api/apps/pub-app/versions") || url.startsWith("/api/apps/unpub-app/versions")) {
        return new Response(JSON.stringify(versionsBody), { status: 200 })
      }
      if (url.startsWith("/api/apps")) return new Response(JSON.stringify({ apps: [pubApp, unpubApp] }), { status: 200 })
      return new Response(JSON.stringify({ error: { code: "NOT_FOUND", message: "no route" } }), { status: 404 })
    })
  }

  it("已上架应用显示下架按钮，点击后 POST unpublish 并提示数据保留", async () => {
    const fetchMock = listingFetch()
    vi.stubGlobal("fetch", fetchMock)
    renderApp("/versions")
    await screen.findByRole("option", { name: "已上架应用（pub-app）" })
    fireEvent.change(screen.getByLabelText("选择应用"), { target: { value: "pub-app" } })
    expect(await screen.findByText("状态：已上架")).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "下架应用" }))
    expect(await screen.findByText("已下架：门户不再展示，数据保留，可随时重新上架。")).toBeInTheDocument()
    expect(
      fetchMock.mock.calls.some(([u, i]) => String(u) === "/api/apps/pub-app/unpublish" && (i as RequestInit)?.method === "POST"),
    ).toBe(true)
  })

  it("已下架应用显示重新上架按钮，点击后 POST publish 并提示恢复展示", async () => {
    const fetchMock = listingFetch()
    vi.stubGlobal("fetch", fetchMock)
    renderApp("/versions")
    await screen.findByRole("option", { name: "已下架应用（unpub-app）" })
    fireEvent.change(screen.getByLabelText("选择应用"), { target: { value: "unpub-app" } })
    expect(await screen.findByText("状态：已下架")).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "重新上架" }))
    expect(await screen.findByText("已重新上架，门户恢复展示。")).toBeInTheDocument()
    expect(
      fetchMock.mock.calls.some(([u, i]) => String(u) === "/api/apps/unpub-app/publish" && (i as RequestInit)?.method === "POST"),
    ).toBe(true)
  })
})
