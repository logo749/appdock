import { Rocket } from "lucide-react"
import { useCallback, useEffect, useState } from "react"
import manifest from "../app.json"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { fetchDevToken, from, initPlatform } from "@/lib/platform"

interface Todo {
  id: number
  title: string
  done: boolean
  created_at: string
}

// 示例 CRUD 页（T018）：todos 表的增删改查，演示 lib/platform 的标准用法。
// 生产：门户 iframe postMessage 注入 token；本地 dev：localStorage 放门户会话 JWT
// （键 appdock_dev_token），SDK 经 /api 代理换发数据 token。Agent 以此为起点开发业务页面。
export default function App() {
  const [todos, setTodos] = useState<Todo[]>([])
  const [title, setTitle] = useState("")
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)

  const refresh = useCallback(async () => {
    const rows = (await from("todos").select({ order: "created_at.desc", limit: 100 })) as Todo[]
    setTodos(rows)
  }, [])

  useEffect(() => {
    const portalToken = localStorage.getItem("appdock_dev_token")
    const boot = portalToken
      ? fetchDevToken(manifest.name, portalToken).then((token) => initPlatform({ token, slug: manifest.name }))
      : initPlatform()
    boot
      .then(refresh)
      .catch((e: Error) => setError(e.message))
      .finally(() => setLoading(false))
  }, [refresh])

  const run = async (fn: () => Promise<unknown>) => {
    setBusy(true)
    setError("")
    try {
      await fn()
      await refresh()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const add = () => {
    const t = title.trim()
    if (!t) return
    void run(async () => {
      await from("todos").insert([{ title: t, done: false }])
      setTitle("")
    })
  }

  return (
    <div className="mx-auto max-w-3xl p-8">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Rocket className="size-5" />
            {manifest.displayName}
          </CardTitle>
          <CardDescription>{manifest.description ?? "由 AppDock 模板生成"}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {error && <p className="text-destructive text-sm">{error}</p>}
          <form
            className="flex gap-3"
            onSubmit={(e) => {
              e.preventDefault()
              add()
            }}
          >
            <Input
              aria-label="待办标题"
              placeholder="新增待办…"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
            />
            <Button type="submit" disabled={busy || !title.trim()}>
              添加
            </Button>
          </form>
          {loading ? (
            <p className="text-muted-foreground text-sm">加载中…</p>
          ) : todos.length === 0 ? (
            <p className="text-muted-foreground text-sm">暂无待办，添加第一条吧。</p>
          ) : (
            <ul className="flex flex-col gap-2">
              {todos.map((t) => (
                <li key={t.id} className="flex items-center gap-3 rounded-md border p-3">
                  <input
                    type="checkbox"
                    aria-label={`完成 ${t.title}`}
                    checked={t.done}
                    disabled={busy}
                    onChange={() =>
                      void run(() => from("todos").update({ done: !t.done }, [{ col: "id", op: "eq", value: t.id }]))
                    }
                  />
                  <span className={t.done ? "flex-1 line-through opacity-60" : "flex-1"}>{t.title}</span>
                  <Button
                    size="sm"
                    variant="destructive"
                    disabled={busy}
                    onClick={() => void run(() => from("todos").delete([{ col: "id", op: "eq", value: t.id }]))}
                  >
                    删除
                  </Button>
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
