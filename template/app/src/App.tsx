import { Rocket } from "lucide-react"
import manifest from "../app.json"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"

// 模板占位页：Agent 在此基础上开发业务页面（数据访问用 @/lib/platform）。
export default function App() {
  return (
    <div className="mx-auto max-w-3xl p-8">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Rocket className="size-5" />
            {manifest.displayName}
          </CardTitle>
          <CardDescription>{manifest.description ?? "由 AppDock 模板生成"}</CardDescription>
        </CardHeader>
        <CardContent>
          <p className="text-muted-foreground text-sm">
            在 src/App.tsx 开发你的业务页面；通过 lib/platform.ts 访问本应用数据表。
          </p>
        </CardContent>
      </Card>
    </div>
  )
}
