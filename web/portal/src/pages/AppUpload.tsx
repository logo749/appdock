import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { UploadCloud } from "lucide-react"
import { useRef, useState } from "react"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { api, ApiError, type AppSummary, type PublishResult } from "@/lib/api"

const MAX_ZIP = 52428800 // 50MB，与后端一致

// T023：网页通道发布（拖拽/选择 zip → multipart 同步发布，与 MCP publish_app 同 Service）。
export default function AppUpload() {
  const queryClient = useQueryClient()
  const apps = useQuery({ queryKey: ["apps"], queryFn: api.listApps })
  const me = useQuery({ queryKey: ["me"], queryFn: api.me })
  const [slug, setSlug] = useState("")
  const [file, setFile] = useState<File | null>(null)
  const [dragOver, setDragOver] = useState(false)
  const [error, setError] = useState("")
  const [result, setResult] = useState<PublishResult | null>(null)
  const inputRef = useRef<HTMLInputElement>(null)

  // 可管理的应用：本人拥有的 + admin 全部（与后端 RequireManage 门禁一致）。
  const manageable = (apps.data?.apps ?? []).filter(
    (a) => me.data && (me.data.role === "admin" || a.owner_id === me.data.id),
  )

  const pickFile = (f: File | null | undefined) => {
    setError("")
    setResult(null)
    if (!f) return
    if (!f.name.toLowerCase().endsWith(".zip")) {
      setError("仅支持 .zip 产物包")
      return
    }
    if (f.size > MAX_ZIP) {
      setError(`发布包超限：${(f.size / 1048576).toFixed(1)}MB > 50MB`)
      return
    }
    if (f.size === 0) {
      setError("文件为空")
      return
    }
    setFile(f)
  }

  const upload = useMutation({
    mutationFn: () => api.uploadApp(slug, file as File),
    onSuccess: (res) => {
      setResult(res)
      setError("")
      setFile(null)
      queryClient.invalidateQueries({ queryKey: ["apps"] })
      queryClient.invalidateQueries({ queryKey: ["versions", slug] })
    },
    onError: (e) => setError(e instanceof ApiError ? `[${e.code}] ${e.message}` : e.message),
  })

  const canSubmit = !!slug && !!file && !upload.isPending

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-6 p-8">
      <Card>
        <CardHeader>
          <CardTitle>发布应用（网页通道）</CardTitle>
          <CardDescription>
            上传构建产物 zip（含 app.json 与入口 HTML），平台同步校验并落位发布。与本地 Agent 的 MCP 发布走同一套校验。
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <div className="flex flex-col gap-2">
            <label className="text-sm font-medium" htmlFor="app-select">
              目标应用
            </label>
            <select
              id="app-select"
              className="border-input bg-background h-9 rounded-md border px-3 text-sm"
              value={slug}
              onChange={(e) => {
                setSlug(e.target.value)
                setResult(null)
              }}
            >
              <option value="">请选择应用…</option>
              {manageable.map((a: AppSummary) => (
                <option key={a.slug} value={a.slug}>
                  {a.display_name}（{a.slug}）
                </option>
              ))}
            </select>
            {apps.isSuccess && manageable.length === 0 && (
              <p className="text-muted-foreground text-sm">暂无可管理的应用，请先通过 Agent 或接口创建应用。</p>
            )}
          </div>

          <div
            className={`flex flex-col items-center justify-center gap-2 rounded-md border-2 border-dashed p-8 text-center ${
              dragOver ? "border-primary bg-accent" : "border-input"
            }`}
            onDragOver={(e) => {
              e.preventDefault()
              setDragOver(true)
            }}
            onDragLeave={() => setDragOver(false)}
            onDrop={(e) => {
              e.preventDefault()
              setDragOver(false)
              pickFile(e.dataTransfer.files?.[0])
            }}
            data-testid="dropzone"
          >
            <UploadCloud className="text-muted-foreground size-8" />
            <p className="text-sm">拖拽 zip 到此处，或</p>
            <Button variant="outline" size="sm" onClick={() => inputRef.current?.click()}>
              选择文件
            </Button>
            <input
              ref={inputRef}
              type="file"
              accept=".zip,application/zip"
              className="hidden"
              data-testid="file-input"
              onChange={(e) => pickFile(e.target.files?.[0])}
            />
            {file && <p className="text-sm font-medium">{file.name}（{(file.size / 1024).toFixed(1)}KB）</p>}
          </div>

          {error && <p className="text-destructive text-sm">{error}</p>}

          <Button disabled={!canSubmit} onClick={() => upload.mutate()}>
            {upload.isPending ? "发布中…" : "发布"}
          </Button>

          {result && (
            <div className="rounded-md border border-green-300 bg-green-50 p-4 text-sm">
              <p className="font-medium">发布成功：版本 v{result.version}（{result.semver}）</p>
              <p className="mt-1">
                访问地址：
                <a className="underline" href={result.url} target="_blank" rel="noreferrer">
                  {result.url}
                </a>
              </p>
              <p className="text-muted-foreground mt-1">发布时间：{new Date(result.published_at).toLocaleString()}</p>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
