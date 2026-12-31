import { useQuery } from "@tanstack/react-query"
import { Boxes, Search } from "lucide-react"
import { useMemo, useState } from "react"
import { Link } from "react-router-dom"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { api, type AppSummary } from "@/lib/api"

const STATUS_LABEL: Record<AppSummary["status"], string> = {
  published: "已上架",
  draft: "开发中",
  unpublished: "已下架",
}

// T024：门户主页——左侧应用列表（名称/图标/描述/负责人/当前版本）+ 搜索，点击在门户内打开（US4 场景 1）。
export default function Home() {
  const apps = useQuery({ queryKey: ["apps"], queryFn: api.listApps })
  const [q, setQ] = useState("")

  const list = apps.data?.apps ?? []
  const filtered = useMemo(() => {
    const kw = q.trim().toLowerCase()
    if (!kw) return list
    return list.filter((a) =>
      [a.display_name, a.slug, a.description].some((s) => s.toLowerCase().includes(kw)),
    )
  }, [list, q])

  return (
    <div className="mx-auto flex max-w-6xl gap-6 p-6">
      <aside className="w-80 shrink-0">
        <div className="relative mb-3">
          <Search className="text-muted-foreground absolute top-2.5 left-2 size-4" />
          <Input
            className="pl-8"
            placeholder="搜索应用（名称/标识/描述）"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            aria-label="搜索应用"
          />
        </div>
        {apps.isLoading && <p className="text-muted-foreground text-sm">加载中…</p>}
        {apps.isError && <p className="text-destructive text-sm">应用列表加载失败。</p>}
        {apps.isSuccess && filtered.length === 0 && (
          <p className="text-muted-foreground text-sm">
            {list.length === 0 ? "暂无应用。通过本地 Agent（MCP）或“发布应用”页上传第一个应用。" : "无匹配应用。"}
          </p>
        )}
        <ul className="flex flex-col gap-2">
          {filtered.map((a) => (
            <li key={a.slug}>
              <Link
                to={`/view/${a.slug}`}
                className="hover:bg-accent block rounded-md border p-3"
                aria-label={`打开 ${a.display_name}`}
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="truncate text-sm font-medium">{a.display_name}</span>
                  <span className="text-muted-foreground shrink-0 text-xs">
                    {a.current_version != null ? `v${a.current_version}` : STATUS_LABEL[a.status]}
                  </span>
                </div>
                <p className="text-muted-foreground mt-1 truncate text-xs">{a.slug}</p>
                {a.description && <p className="mt-1 line-clamp-2 text-xs">{a.description}</p>}
                <p className="text-muted-foreground mt-1 text-xs">负责人：{a.owner_name || "—"}</p>
              </Link>
            </li>
          ))}
        </ul>
      </aside>
      <div className="min-w-0 flex-1">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Boxes className="size-5" />
              应用码头
            </CardTitle>
            <CardDescription>点击左侧应用在门户内打开；各应用数据相互隔离。</CardDescription>
          </CardHeader>
          <CardContent className="text-sm">
            <p>
              共 {list.length} 个应用（含本人开发中应用）。开发新应用：到“接入凭据”下载接入包，本地 Agent 经 MCP
              开发并发布；或直接在“发布应用”页上传构建产物 zip。
            </p>
          </CardContent>
        </Card>
      </div>
    </div>
  )
}
