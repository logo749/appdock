import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"

// 占位主页：应用卡片列表在 T024 接入真实数据（页头/导航由 App Layout 提供）。
export default function Home() {
  return (
    <div className="mx-auto max-w-5xl p-8">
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
