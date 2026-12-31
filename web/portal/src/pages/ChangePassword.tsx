import { zodResolver } from "@hookform/resolvers/zod"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useForm } from "react-hook-form"
import { useNavigate } from "react-router-dom"
import { z } from "zod"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { api } from "@/lib/api"

const schema = z
  .object({
    old_password: z.string().min(1, "请输入原密码"),
    new_password: z.string().min(10, "新密码至少 10 字符"),
    confirm: z.string(),
  })
  .refine((v) => v.new_password === v.confirm, { path: ["confirm"], message: "两次输入不一致" })

type Values = z.infer<typeof schema>

// 强制改密页：must_change_password 状态下唯一可用功能（后端豁免 /api/me 与本接口）。
export default function ChangePassword() {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const form = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { old_password: "", new_password: "", confirm: "" },
  })

  const change = useMutation({
    mutationFn: (v: Values) => api.changePassword(v.old_password, v.new_password),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["me"] })
      navigate("/", { replace: true })
    },
  })

  const field = (name: keyof Values, label: string, autoComplete: string) => (
    <div className="flex flex-col gap-2">
      <label className="text-sm font-medium" htmlFor={name}>
        {label}
      </label>
      <Input id={name} type="password" autoComplete={autoComplete} {...form.register(name)} />
      {form.formState.errors[name] && (
        <p className="text-destructive text-xs">{form.formState.errors[name]?.message}</p>
      )}
    </div>
  )

  return (
    <div className="flex min-h-screen items-center justify-center p-8">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle>修改初始密码</CardTitle>
          <CardDescription>首次登录或密码被重置后须修改密码才能使用平台</CardDescription>
        </CardHeader>
        <CardContent>
          <form className="flex flex-col gap-4" onSubmit={form.handleSubmit((v) => change.mutate(v))}>
            {field("old_password", "原密码", "current-password")}
            {field("new_password", "新密码（至少 10 字符）", "new-password")}
            {field("confirm", "确认新密码", "new-password")}
            {change.isError && <p className="text-destructive text-sm">{change.error.message}</p>}
            <Button type="submit" disabled={change.isPending}>
              {change.isPending ? "提交中…" : "修改密码"}
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>
  )
}
