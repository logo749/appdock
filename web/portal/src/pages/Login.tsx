import { zodResolver } from "@hookform/resolvers/zod"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useForm } from "react-hook-form"
import { useNavigate } from "react-router-dom"
import { z } from "zod"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { api, setToken } from "@/lib/api"

const loginSchema = z.object({
  username: z.string().min(1, "请输入用户名"),
  password: z.string().min(1, "请输入密码"),
})

type LoginValues = z.infer<typeof loginSchema>

// T012：真实登录。首登强制改密 → /change-password；否则进主页。
export default function Login() {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const form = useForm<LoginValues>({
    resolver: zodResolver(loginSchema),
    defaultValues: { username: "", password: "" },
  })

  const login = useMutation({
    mutationFn: (v: LoginValues) => api.login(v.username, v.password),
    onSuccess: async (data) => {
      setToken(data.token)
      await queryClient.invalidateQueries({ queryKey: ["me"] })
      navigate(data.must_change_password ? "/change-password" : "/", { replace: true })
    },
  })

  return (
    <div className="flex min-h-screen items-center justify-center p-8">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle>登录 AppDock</CardTitle>
          <CardDescription>账号由管理员创建</CardDescription>
        </CardHeader>
        <CardContent>
          <form className="flex flex-col gap-4" onSubmit={form.handleSubmit((v) => login.mutate(v))}>
            <div className="flex flex-col gap-2">
              <label className="text-sm font-medium" htmlFor="username">
                用户名
              </label>
              <Input id="username" autoComplete="username" {...form.register("username")} />
              {form.formState.errors.username && (
                <p className="text-destructive text-xs">{form.formState.errors.username.message}</p>
              )}
            </div>
            <div className="flex flex-col gap-2">
              <label className="text-sm font-medium" htmlFor="password">
                密码
              </label>
              <Input id="password" type="password" autoComplete="current-password" {...form.register("password")} />
              {form.formState.errors.password && (
                <p className="text-destructive text-xs">{form.formState.errors.password.message}</p>
              )}
            </div>
            {login.isError && <p className="text-destructive text-sm">{login.error.message}</p>}
            <Button type="submit" disabled={login.isPending}>
              {login.isPending ? "登录中…" : "登录"}
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>
  )
}
