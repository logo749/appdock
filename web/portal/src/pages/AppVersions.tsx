import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useState } from "react"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { ApiError, api, type AppSummary } from "@/lib/api"

// T023：版本历史（owner/admin）；T026：回滚到任一保留版本（软链原子切换）。
export default function AppVersions() {
  const queryClient = useQueryClient()
  const apps = useQuery({ queryKey: ["apps"], queryFn: api.listApps })
  const me = useQuery({ queryKey: ["me"], queryFn: api.me })
  const [slug, setSlug] = useState("")
  const [notice, setNotice] = useState("")
  const [error, setError] = useState("")

  const manageable = (apps.data?.apps ?? []).filter(
    (a) => me.data && (me.data.role === "admin" || a.owner_id === me.data.id),
  )
  const versions = useQuery({
    queryKey: ["versions", slug],
    queryFn: () => api.listVersions(slug),
    enabled: !!slug,
  })
  const rollback = useMutation({
    mutationFn: (version: number) => api.rollbackApp(slug, version),
    onSuccess: (res) => {
      setError("")
      setNotice(`已回滚到 v${res.current_version}，刷新应用页面即可看到旧版。`)
      queryClient.invalidateQueries({ queryKey: ["versions", slug] })
      queryClient.invalidateQueries({ queryKey: ["apps"] })
    },
    onError: (err) => {
      setNotice("")
      setError(err instanceof ApiError ? `[${err.code}] ${err.message}` : "回滚失败，请稍后重试。")
    },
  })
  // T027（US6）：下架/重新上架（数据保留）。
  const listing = useMutation({
    mutationFn: (target: "unpublish" | "publish") =>
      target === "unpublish" ? api.unpublishApp(slug) : api.republishApp(slug),
    onSuccess: (app) => {
      setError("")
      setNotice(app.status === "unpublished" ? "已下架：门户不再展示，数据保留，可随时重新上架。" : "已重新上架，门户恢复展示。")
      queryClient.invalidateQueries({ queryKey: ["apps"] })
    },
    onError: (err) => {
      setNotice("")
      setError(err instanceof ApiError ? `[${err.code}] ${err.message}` : "操作失败，请稍后重试。")
    },
  })
  const selected = manageable.find((a) => a.slug === slug)

  return (
    <div className="mx-auto flex max-w-4xl flex-col gap-6 p-8">
      <Card>
        <CardHeader>
          <CardTitle>版本历史</CardTitle>
          <CardDescription>查看应用的历史发布版本；当前生效版本以“当前”标记，可将任一保留版本一键回滚（秒级生效）。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <div className="flex flex-col gap-2">
            <label className="text-sm font-medium" htmlFor="ver-app-select">
              选择应用
            </label>
            <select
              id="ver-app-select"
              className="border-input bg-background h-9 rounded-md border px-3 text-sm"
              value={slug}
              onChange={(e) => setSlug(e.target.value)}
            >
              <option value="">请选择应用…</option>
              {manageable.map((a: AppSummary) => (
                <option key={a.slug} value={a.slug}>
                  {a.display_name}（{a.slug}）
                </option>
              ))}
            </select>
          </div>

          {!slug && <p className="text-muted-foreground text-sm">请选择一个应用以查看版本历史。</p>}
          {slug && selected && (
            <div className="flex items-center gap-3 text-sm">
              <span className="text-muted-foreground">
                状态：{selected.status === "published" ? "已上架" : selected.status === "unpublished" ? "已下架" : "开发中（草稿）"}
              </span>
              {selected.status === "published" && (
                <Button variant="outline" size="sm" disabled={listing.isPending} onClick={() => listing.mutate("unpublish")}>
                  下架应用
                </Button>
              )}
              {selected.status === "unpublished" && (
                <Button variant="outline" size="sm" disabled={listing.isPending} onClick={() => listing.mutate("publish")}>
                  重新上架
                </Button>
              )}
            </div>
          )}
          {notice && <p className="text-sm text-green-700">{notice}</p>}
          {error && <p className="text-destructive text-sm">{error}</p>}
          {slug && versions.isLoading && <p className="text-muted-foreground text-sm">加载中…</p>}
          {slug && versions.isError && <p className="text-destructive text-sm">版本列表加载失败。</p>}
          {slug && versions.isSuccess && (versions.data?.versions.length ?? 0) === 0 && (
            <p className="text-muted-foreground text-sm">该应用尚无已发布版本。</p>
          )}
          {slug && versions.isSuccess && (versions.data?.versions.length ?? 0) > 0 && (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>版本</TableHead>
                  <TableHead>语义版本</TableHead>
                  <TableHead>通道</TableHead>
                  <TableHead>发布时间</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {(versions.data?.versions ?? []).map((v) => (
                  <TableRow key={v.version}>
                    <TableCell className="font-medium">v{v.version}</TableCell>
                    <TableCell>{v.semver}</TableCell>
                    <TableCell>{v.channel === "mcp" ? "Agent（MCP）" : "网页"}</TableCell>
                    <TableCell>{new Date(v.created_at).toLocaleString()}</TableCell>
                    <TableCell>
                      {v.is_current ? (
                        <span className="rounded bg-green-100 px-2 py-0.5 text-xs font-medium text-green-700">当前</span>
                      ) : (
                        <span className="text-muted-foreground text-xs">历史</span>
                      )}
                    </TableCell>
                    <TableCell>
                      {!v.is_current && (
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={rollback.isPending}
                          onClick={() => rollback.mutate(v.version)}
                        >
                          回滚到 v{v.version}
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
