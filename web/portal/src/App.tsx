import { Route, Routes } from "react-router-dom"
import Home from "@/pages/Home"
import Login from "@/pages/Login"

// 路由骨架：占位页在后续任务替换为真实功能（T012 登录/用户管理，T024 主页，T023 发布页）。
export default function App() {
  return (
    <Routes>
      <Route path="/" element={<Home />} />
      <Route path="/login" element={<Login />} />
      <Route path="*" element={<Home />} />
    </Routes>
  )
}
