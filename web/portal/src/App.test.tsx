import { render, screen } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { describe, expect, it } from "vitest"
import App from "./App"

describe("门户路由骨架", () => {
  it("首页渲染平台标题", () => {
    render(
      <MemoryRouter initialEntries={["/"]}>
        <App />
      </MemoryRouter>,
    )
    expect(screen.getByText("AppDock 应用码头")).toBeInTheDocument()
  })

  it("登录页渲染表单", () => {
    render(
      <MemoryRouter initialEntries={["/login"]}>
        <App />
      </MemoryRouter>,
    )
    expect(screen.getByText("登录 AppDock")).toBeInTheDocument()
    expect(screen.getByLabelText("用户名")).toBeInTheDocument()
  })
})
