import { useQuery, useQueryClient } from "@tanstack/react-query"
import type { ReactNode } from "react"
import { Boxes } from "lucide-react"
import { Link, Navigate, Route, Routes, useLocation, useNavigate } from "react-router-dom"
import { Button } from "@/components/ui/button"
import { api, clearToken, getToken, type Me } from "@/lib/api"
import AppUpload from "@/pages/AppUpload"
import AppVersions from "@/pages/AppVersions"
import AppView from "@/pages/AppView"
import Audit from "@/pages/Audit"
import ChangePassword from "@/pages/ChangePassword"
import Data from "@/pages/Data"
import Home from "@/pages/Home"
import Keys from "@/pages/Keys"
import Login from "@/pages/Login"
import Users from "@/pages/Users"

// 会话守卫：无 token → 登录页；me 失败（401 已由 api 层清 token）→ 登录页；
// 强制改密期 → 只允许 /change-password（与后端门禁一致）。
function RequireSession({ children }: { children: ReactNode }) {
  const location = useLocation()
  const token = getToken()
  const me = useQuery({ queryKey: ["me"], queryFn: api.me, enabled: !!token, retry: false })

  if (!token) return <Navigate to="/login" replace />
  if (me.isLoading) return <p className="text-muted-foreground p-8 text-sm">加载中…</p>
  if (me.isError || !me.data) return <Navigate to="/login" replace />
  if (me.data.must_change_password && location.pathname !== "/change-password") {
    return <Navigate to="/change-password" replace />
  }
  return <Layout user={me.data}>{children}</Layout>
}

function Layout({ user, children }: { user: Me; children: ReactNode }) {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  // 002：数据管理入口仅 admin 或拥有可管理应用的成员可见（与 Data 页共享缓存键）。
  const dataApps = useQuery({
    queryKey: ["data-apps"],
    queryFn: api.listDataApps,
    enabled: user.role !== "admin",
    retry: false,
  })
  const showDataNav = user.role === "admin" || (dataApps.data?.items.length ?? 0) > 0
  const logout = () => {
    clearToken()
    queryClient.clear()
    navigate("/login", { replace: true })
  }
  return (
    <div className="min-h-screen">
      <header className="border-b">
        <div className="mx-auto flex max-w-5xl items-center justify-between p-4">
          <div className="flex items-center gap-3">
            <Boxes className="size-7" />
            <h1 className="text-lg font-semibold">AppDock 应用码头</h1>
            <nav className="ml-6 flex gap-4 text-sm">
              <Link className="hover:underline" to="/">
                应用
              </Link>
              <Link className="hover:underline" to="/publish">
                发布应用
              </Link>
              <Link className="hover:underline" to="/versions">
                版本历史
              </Link>
              {showDataNav && (
                <Link className="hover:underline" to="/data">
                  数据管理
                </Link>
              )}
              <Link className="hover:underline" to="/keys">
                接入凭据
              </Link>
              {user.role === "admin" && (
                <Link className="hover:underline" to="/users">
                  用户管理
                </Link>
              )}
              {user.role === "admin" && (
                <Link className="hover:underline" to="/audit">
                  审计日志
                </Link>
              )}
            </nav>
          </div>
          <div className="flex items-center gap-3 text-sm">
            <span className="text-muted-foreground">
              {user.username}（{user.role}）
            </span>
            <Button size="sm" variant="outline" onClick={logout}>
              退出
            </Button>
          </div>
        </div>
      </header>
      {children}
    </div>
  )
}

export default function App() {
  return (
    <Routes>
      <Route path="/login" element={<Login />} />
      <Route
        path="/change-password"
        element={
          <RequireSession>
            <ChangePassword />
          </RequireSession>
        }
      />
      <Route
        path="/keys"
        element={
          <RequireSession>
            <Keys />
          </RequireSession>
        }
      />
      <Route
        path="/publish"
        element={
          <RequireSession>
            <AppUpload />
          </RequireSession>
        }
      />
      <Route
        path="/versions"
        element={
          <RequireSession>
            <AppVersions />
          </RequireSession>
        }
      />
      <Route
        path="/data"
        element={
          <RequireSession>
            <Data />
          </RequireSession>
        }
      />
      <Route
        path="/view/:slug"
        element={
          <RequireSession>
            <AppView />
          </RequireSession>
        }
      />
      <Route
        path="/users"
        element={
          <RequireSession>
            <Users />
          </RequireSession>
        }
      />
      <Route
        path="/audit"
        element={
          <RequireSession>
            <Audit />
          </RequireSession>
        }
      />
      <Route
        path="/"
        element={
          <RequireSession>
            <Home />
          </RequireSession>
        }
      />
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  )
}
