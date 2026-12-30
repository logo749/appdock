import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"
import App from "./App"

describe("模板占位页", () => {
  it("渲染 app.json 中的应用名", () => {
    render(<App />)
    expect(screen.getByText("示例应用")).toBeInTheDocument()
  })
})
