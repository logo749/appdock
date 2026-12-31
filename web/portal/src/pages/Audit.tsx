import { useQuery } from "@tanstack/react-query"
import { useState } from "react"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { api } from "@/lib/api"

// T027（US6）：审计日志页（admin）。action 精确过滤 + 操作人用户名过滤 + 分页。
const ACTION_OPTIONS: { value: string; label: string }[] = [
  { value: "auth.login", label: "登录" },
  { value: "auth.change_password", label: "修改密码" },
  { value: "auth.admin_denied", label: "越权拒绝" },
  { value: "user.create", label: "创建账号" },
  { value: "user.reset_password", label: "重置密码" },
  { value: "user.disable", label: "禁用账号" },
  { value: "user.enable", label: "启用账号" },
  { value: "app.create", label: "创建应用" },
  { value: "model.create_table", label: "建表" },
  { value: "model.add_column", label: "加列" },
  { value: "upload.create", label: "上传会话" },
  { value: "app.publish", label: "发布" },
  { value: "app.rollback", label: "回滚" },
  { value: "app.unpublish", label: "下架" },
  { value: "app.republish", label: "重新上架" },
  { value: "key.create", label: "签发凭据" },
  { value: "key.revoke", label: "吊销凭据" },
  { value: "skillpack.download", label: "下载接入包" },
  { value: "data.delete", label: "数据删除" },
]

function resultBadge(result: string) {
  if (result === "ok") return <span className="rounded bg-green-100 px-2 py-0.5 text-xs font-medium text-green-700">成功</span>
  if (result === "denied") return <span className="rounded bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-700">拒绝</span>
  return <span className="rounded bg-red-100 px-2 py-0.5 text-xs font-medium text-red-700">失败</span>
}

export default function Audit() {
  const [action, setAction] = useState("")
  const [actorInput, setActorInput] = useState("")
  const [actor, setActor] = useState("")
  const [page, setPage] = useState(1)

  const audit = useQuery({
    queryKey: ["audit", action, actor, page],
    queryFn: () => api.listAudit({ action, actor, page }),
    retry: false,
  })
  const total = audit.data?.total ?? 0
  const pageSize = audit.data?.page_size ?? 20
  const totalPages = Math.max(1, Math.ceil(total / pageSize))

  return (
    <div className="mx-auto flex max-w-5xl flex-col gap-6 p-8">
      <Card>
        <CardHeader>
          <CardTitle>审计日志</CardTitle>
          <CardDescription>平台关键操作记录（登录、账号管理、建模、发布、回滚、下架）；仅管理员可查。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <div className="flex flex-wrap items-end gap-4">
            <div className="flex flex-col gap-2">
              <label className="text-sm font-medium" htmlFor="audit-action">
                操作类型
              </label>
              <select
                id="audit-action"
                className="border-input bg-background h-9 rounded-md border px-3 text-sm"
                value={action}
                onChange={(e) => {
                  setAction(e.target.value)
                  setPage(1)
                }}
              >
                <option value="">全部操作</option>
                {ACTION_OPTIONS.map((o) => (
                  <option key={o.value} value={o.value}>
                    {o.label}（{o.value}）
                  </option>
                ))}
              </select>
            </div>
            <form
              className="flex items-end gap-2"
              onSubmit={(e) => {
                e.preventDefault()
                setActor(actorInput.trim())
                setPage(1)
              }}
            >
              <div className="flex flex-col gap-2">
                <label className="text-sm font-medium" htmlFor="audit-actor">
                  操作人
                </label>
                <Input
                  id="audit-actor"
                  placeholder="用户名"
                  value={actorInput}
                  onChange={(e) => setActorInput(e.target.value)}
                />
              </div>
              <Button type="submit" variant="outline">
                筛选
              </Button>
            </form>
          </div>

          {audit.isLoading && <p className="text-muted-foreground text-sm">加载中…</p>}
          {audit.isError && <p className="text-destructive text-sm">审计查询失败（需要管理员权限）。</p>}
          {audit.isSuccess && total === 0 && <p className="text-muted-foreground text-sm">无匹配的审计记录。</p>}
          {audit.isSuccess && total > 0 && (
            <>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>时间</TableHead>
                    <TableHead>操作人</TableHead>
                    <TableHead>操作</TableHead>
                    <TableHead>对象</TableHead>
                    <TableHead>结果</TableHead>
                    <TableHead>详情</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(audit.data?.items ?? []).map((r) => (
                    <TableRow key={r.id}>
                      <TableCell className="whitespace-nowrap">{new Date(r.created_at).toLocaleString()}</TableCell>
                      <TableCell>{r.actor_name || "（匿名）"}</TableCell>
                      <TableCell className="font-medium">{r.action}</TableCell>
                      <TableCell>
                        {r.object_type}/{r.object_id}
                      </TableCell>
                      <TableCell>{resultBadge(r.result)}</TableCell>
                      <TableCell className="text-muted-foreground max-w-64 truncate text-xs">
                        {JSON.stringify(r.detail)}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              <div className="flex items-center justify-between text-sm">
                <span className="text-muted-foreground">
                  共 {total} 条 · 第 {page}/{totalPages} 页
                </span>
                <div className="flex gap-2">
                  <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => setPage(page - 1)}>
                    上一页
                  </Button>
                  <Button variant="outline" size="sm" disabled={page >= totalPages} onClick={() => setPage(page + 1)}>
                    下一页
                  </Button>
                </div>
              </div>
            </>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
