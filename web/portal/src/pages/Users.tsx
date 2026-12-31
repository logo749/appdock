import { zodResolver } from "@hookform/resolvers/zod"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useState } from "react"
import { useForm } from "react-hook-form"
import { z } from "zod"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { api, type User } from "@/lib/api"

const createSchema = z.object({
  username: z.string().regex(/^[a-z0-9_.-]{2,32}$/, "2–32 位小写字母/数字/_.-"),
  role: z.enum(["admin", "member"]),
  initial_password: z.string().min(10, "初始密码至少 10 字符"),
})
type CreateValues = z.infer<typeof createSchema>

// T012：用户管理（admin）。建号即强制改密；禁用即时生效；重置密码后强制改密。
export default function Users() {
  const queryClient = useQueryClient()
  const me = useQuery({ queryKey: ["me"], queryFn: api.me })
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.listUsers(1), enabled: me.data?.role === "admin" })
  const [resetTarget, setResetTarget] = useState<User | null>(null)
  const [resetPw, setResetPw] = useState("")
  const [actionError, setActionError] = useState("")

  const form = useForm<CreateValues>({
    resolver: zodResolver(createSchema),
    defaultValues: { username: "", role: "member", initial_password: "" },
  })

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["users"] })
  const create = useMutation({
    mutationFn: (v: CreateValues) => api.createUser(v),
    onSuccess: () => {
      form.reset()
      setActionError("")
      invalidate()
    },
    onError: (e) => setActionError(e.message),
  })
  const reset = useMutation({
    mutationFn: () => api.resetPassword(resetTarget!.id, resetPw),
    onSuccess: () => {
      setResetTarget(null)
      setResetPw("")
      setActionError("")
      invalidate()
    },
    onError: (e) => setActionError(e.message),
  })
  const toggle = useMutation({
    mutationFn: (u: User) => api.setDisabled(u.id, !u.disabled),
    onSuccess: () => {
      setActionError("")
      invalidate()
    },
    onError: (e) => setActionError(e.message),
  })

  if (me.data && me.data.role !== "admin") {
    return <p className="p-8 text-sm text-muted-foreground">需要管理员权限。</p>
  }

  return (
    <div className="mx-auto flex max-w-4xl flex-col gap-6 p-8">
      <Card>
        <CardHeader>
          <CardTitle>创建账号</CardTitle>
          <CardDescription>新账号首次登录须修改初始密码</CardDescription>
        </CardHeader>
        <CardContent>
          <form
            className="flex flex-wrap items-end gap-4"
            onSubmit={form.handleSubmit((v) => create.mutate(v))}
          >
            <div className="flex flex-col gap-2">
              <label className="text-sm font-medium" htmlFor="new-username">
                用户名
              </label>
              <Input id="new-username" {...form.register("username")} />
              {form.formState.errors.username && (
                <p className="text-destructive text-xs">{form.formState.errors.username.message}</p>
              )}
            </div>
            <div className="flex flex-col gap-2">
              <label className="text-sm font-medium" htmlFor="new-role">
                角色
              </label>
              <select
                id="new-role"
                className="border-input h-9 rounded-md border bg-transparent px-3 text-sm"
                {...form.register("role")}
              >
                <option value="member">member</option>
                <option value="admin">admin</option>
              </select>
            </div>
            <div className="flex flex-col gap-2">
              <label className="text-sm font-medium" htmlFor="new-password">
                初始密码
              </label>
              <Input id="new-password" type="text" autoComplete="off" {...form.register("initial_password")} />
              {form.formState.errors.initial_password && (
                <p className="text-destructive text-xs">{form.formState.errors.initial_password.message}</p>
              )}
            </div>
            <Button type="submit" disabled={create.isPending}>
              创建
            </Button>
          </form>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>用户列表</CardTitle>
          <CardDescription>{users.data ? `共 ${users.data.total} 个账号` : "加载中…"}</CardDescription>
        </CardHeader>
        <CardContent>
          {actionError && <p className="text-destructive mb-3 text-sm">{actionError}</p>}
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>用户名</TableHead>
                <TableHead>角色</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {(users.data?.items ?? []).map((u) => (
                <TableRow key={u.id}>
                  <TableCell className="font-medium">{u.username}</TableCell>
                  <TableCell>{u.role}</TableCell>
                  <TableCell>
                    {u.disabled ? "已禁用" : u.must_change_password ? "待改密" : "正常"}
                  </TableCell>
                  <TableCell>
                    <div className="flex gap-2">
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => {
                          setResetTarget(u)
                          setResetPw("")
                        }}
                      >
                        重置密码
                      </Button>
                      <Button
                        size="sm"
                        variant={u.disabled ? "outline" : "destructive"}
                        disabled={toggle.isPending || u.id === me.data?.id}
                        onClick={() => toggle.mutate(u)}
                      >
                        {u.disabled ? "启用" : "禁用"}
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      {resetTarget && (
        <Card>
          <CardHeader>
            <CardTitle>重置 {resetTarget.username} 的密码</CardTitle>
            <CardDescription>重置后该账号首次登录须改密</CardDescription>
          </CardHeader>
          <CardContent>
            <form
              className="flex items-end gap-4"
              onSubmit={(e) => {
                e.preventDefault()
                if (resetPw.length < 10) {
                  setActionError("新密码至少 10 字符")
                  return
                }
                reset.mutate()
              }}
            >
              <div className="flex flex-col gap-2">
                <label className="text-sm font-medium" htmlFor="reset-password">
                  新密码
                </label>
                <Input
                  id="reset-password"
                  type="text"
                  autoComplete="off"
                  value={resetPw}
                  onChange={(e) => setResetPw(e.target.value)}
                />
              </div>
              <Button type="submit" disabled={reset.isPending}>
                确认重置
              </Button>
              <Button type="button" variant="outline" onClick={() => setResetTarget(null)}>
                取消
              </Button>
            </form>
          </CardContent>
        </Card>
      )}
    </div>
  )
}
