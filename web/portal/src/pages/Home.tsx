import { Boxes } from "lucide-react"
import { Link } from "react-router-dom"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"

// 占位主页：应用卡片列表在 T024 接入真实数据。
export default function Home() {
  return (
    <div className="mx-auto max-w-5xl p-8">
      <header className="mb-8 flex items-center justify-between">
        <div className="flex items-center gap-3">
          <Boxes className="size-8" />
          <div>
            <h1 className="text-2xl font-semibold">AppDock 应用码头</h1>
            <p className="text-muted-foreground text-sm">公司内部应用平台</p>
          </div>
        </div>
        <Button asChild variant="outline">
          <Link to="/login">登录</Link>
        </Button>
      </header>
      <Card>
        <CardHeader>
          <CardTitle>应用列表</CardTitle>
          <CardDescription>已上架应用将在此展示（US4 接入）。</CardDescription>
        </CardHeader>
        <CardContent>
          <p className="text-muted-foreground text-sm">暂无应用。通过本地 Agent（MCP）或网页上传发布第一个应用。</p>
        </CardContent>
      </Card>
    </div>
  )
}
