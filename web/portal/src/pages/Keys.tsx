import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useState } from "react"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { api } from "@/lib/api"

// T017：接入凭据（一人一 key，签发即轮换）+ 开发接入包下载。
// 明文 key 仅在签发响应出现一次；接入包每次下载轮换 key。
export default function Keys() {
  const queryClient = useQueryClient()
  const keys = useQuery({ queryKey: ["keys"], queryFn: api.listKeys })
  const [name, setName] = useState("opencode")
  const [freshKey, setFreshKey] = useState("")
  const [copied, setCopied] = useState(false)
  const [actionError, setActionError] = useState("")

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["keys"] })
  const create = useMutation({
    mutationFn: () => api.createKey(name.trim()),
    onSuccess: (data) => {
      setFreshKey(data.key)
      setCopied(false)
      setActionError("")
      invalidate()
    },
    onError: (e) => setActionError(e.message),
  })
  const revoke = useMutation({
    mutationFn: (id: number) => api.revokeKey(id),
    onSuccess: () => {
      setActionError("")
      invalidate()
    },
    onError: (e) => setActionError(e.message),
  })
  const download = useMutation({
    mutationFn: () => api.downloadSkillpack(),
    onSuccess: () => {
      setFreshKey("")
      setActionError("")
      invalidate()
    },
    onError: (e) => setActionError(e.message),
  })

  const copy = async () => {
    await navigator.clipboard.writeText(freshKey)
    setCopied(true)
  }

  return (
    <div className="mx-auto flex max-w-4xl flex-col gap-6 p-8">
      <Card>
        <CardHeader>
          <CardTitle>开发接入包</CardTitle>
          <CardDescription>
            含开发 Skill、前端规范、应用模板与 OpenCode MCP 配置（内嵌本人专属 key）。
            每次下载会轮换 key：旧 key 立即失效，正在使用的 Agent 需更新配置。
          </CardDescription>
        </CardHeader>
        <CardContent>
          <Button onClick={() => download.mutate()} disabled={download.isPending}>
            {download.isPending ? "打包中…" : "下载接入包（zip）"}
          </Button>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>生成 API Key</CardTitle>
          <CardDescription>
            一人一 key：生成新 key 的同时旧 key 自动吊销。明文仅显示这一次，请立即保存。
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <form
            className="flex items-end gap-4"
            onSubmit={(e) => {
              e.preventDefault()
              if (!name.trim() || name.trim().length > 40) {
                setActionError("名称须为 1–40 字符")
                return
              }
              create.mutate()
            }}
          >
            <div className="flex flex-col gap-2">
              <label className="text-sm font-medium" htmlFor="key-name">
                名称
              </label>
              <Input id="key-name" value={name} onChange={(e) => setName(e.target.value)} />
            </div>
            <Button type="submit" disabled={create.isPending}>
              生成
            </Button>
          </form>
          {freshKey && (
            <div className="rounded-md border border-amber-300 bg-amber-50 p-4">
              <p className="mb-2 text-sm font-medium">新 key（仅此一次显示）：</p>
              <code className="block break-all text-xs">{freshKey}</code>
              <div className="mt-3 flex items-center gap-3">
                <Button size="sm" variant="outline" onClick={copy}>
                  {copied ? "已复制" : "复制"}
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setFreshKey("")}>
                  我已保存，关闭
                </Button>
              </div>
            </div>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>我的 Key</CardTitle>
          <CardDescription>吊销即时生效；列表不含明文</CardDescription>
        </CardHeader>
        <CardContent>
          {actionError && <p className="text-destructive mb-3 text-sm">{actionError}</p>}
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>名称</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>创建时间</TableHead>
                <TableHead>最近使用</TableHead>
                <TableHead>操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {(keys.data?.keys ?? []).map((k) => (
                <TableRow key={k.id}>
                  <TableCell className="font-medium">{k.name}</TableCell>
                  <TableCell>{k.revoked_at ? "已吊销" : "有效"}</TableCell>
                  <TableCell>{new Date(k.created_at).toLocaleString()}</TableCell>
                  <TableCell>{k.last_used_at ? new Date(k.last_used_at).toLocaleString() : "—"}</TableCell>
                  <TableCell>
                    <Button
                      size="sm"
                      variant="destructive"
                      disabled={!!k.revoked_at || revoke.isPending}
                      onClick={() => revoke.mutate(k.id)}
                    >
                      吊销
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>
    </div>
  )
}
