import { useQuery } from "@tanstack/react-query"
import { ArrowLeft } from "lucide-react"
import { useCallback, useEffect, useRef, useState } from "react"
import { Link, useParams } from "react-router-dom"
import { Button } from "@/components/ui/button"
import { api, ApiError } from "@/lib/api"

// T024：应用视图——iframe 容器 + postMessage 数据 token 握手（token 不经 URL）。
// 协议与模板 SDK 对齐：应用发 {type:"appdock:ready"}，门户回 {type:"appdock:token",token,slug,restBase}。
// 数据 token 有效期 1h，门户在到期前 5 分钟主动换发并重推（SDK 支持重复推送刷新）。
export default function AppView() {
  const { slug = "" } = useParams()
  const app = useQuery({ queryKey: ["app", slug], queryFn: () => api.getApp(slug), enabled: !!slug, retry: false })
  const iframeRef = useRef<HTMLIFrameElement>(null)
  const tokenRef = useRef("")
  const [tokenError, setTokenError] = useState("")

  const pushToken = useCallback(
    (token: string) => {
      tokenRef.current = token
      iframeRef.current?.contentWindow?.postMessage(
        { type: "appdock:token", token, slug, restBase: "/rest" },
        window.location.origin,
      )
    },
    [slug],
  )

  useEffect(() => {
    if (!slug) return
    let stopped = false
    let timer: number | undefined

    const fetchAndPush = async () => {
      try {
        const res = await api.getAppToken(slug)
        if (stopped) return
        setTokenError("")
        pushToken(res.token)
        // 到期前 5 分钟换发重推；异常短 TTL 兜底 30s。
        timer = window.setTimeout(fetchAndPush, Math.max(res.expires_in - 300, 30) * 1000)
      } catch (e) {
        if (stopped) return
        setTokenError(e instanceof ApiError ? `[${e.code}] ${e.message}` : (e as Error).message)
      }
    }
    fetchAndPush()

    // 应用就绪（含应用内刷新）即重推当前 token；仅接受同源且来自本 iframe 的消息。
    const onMessage = (ev: MessageEvent) => {
      if (ev.origin !== window.location.origin) return
      if (ev.source !== iframeRef.current?.contentWindow) return
      if ((ev.data as { type?: string } | null)?.type === "appdock:ready" && tokenRef.current) {
        pushToken(tokenRef.current)
      }
    }
    window.addEventListener("message", onMessage)
    return () => {
      stopped = true
      if (timer !== undefined) window.clearTimeout(timer)
      window.removeEventListener("message", onMessage)
    }
  }, [slug, pushToken])

  if (app.isError) {
    const e = app.error as ApiError
    return (
      <div className="mx-auto max-w-2xl p-8">
        <p className="text-destructive text-sm">
          无法打开应用：[{e.code}] {e.message}
        </p>
        <Button variant="outline" size="sm" className="mt-4" asChild>
          <Link to="/">返回应用列表</Link>
        </Button>
      </div>
    )
  }

  return (
    <div className="flex h-[calc(100vh-65px)] flex-col">
      <div className="flex items-center gap-4 border-b px-4 py-2 text-sm">
        <Link to="/" className="flex items-center gap-1 hover:underline">
          <ArrowLeft className="size-4" />
          应用列表
        </Link>
        <span className="font-medium">{app.data?.display_name ?? slug}</span>
        {app.data?.current_version != null && (
          <span className="text-muted-foreground">v{app.data.current_version}</span>
        )}
        {app.data?.owner_name && <span className="text-muted-foreground">负责人：{app.data.owner_name}</span>}
      </div>
      {tokenError && <p className="text-destructive px-4 py-2 text-sm">数据凭据获取失败：{tokenError}</p>}
      <iframe
        ref={iframeRef}
        src={`/apps/${slug}/`}
        title={app.data?.display_name ?? slug}
        className="w-full flex-1 border-0"
      />
    </div>
  )
}
