import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useEffect, useState } from "react"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { ApiError, api, type DataColumn, type RecordFilter } from "@/lib/api"

// 002（US1+US2）：数据管理页。选应用→表清单（含记录数）→列结构+记录分页+单列过滤；
// 行内两步删除（确认删除/取消），成功/404 均刷新当前页；浏览不产生审计，删除落 data.delete。
const LIMITS = [20, 50, 100] as const
type Limit = (typeof LIMITS)[number]
const LONG = 40

function Cell({
  value,
  col,
  expanded,
  onToggle,
}: {
  value: unknown
  col: DataColumn
  expanded: boolean
  onToggle: () => void
}) {
  if (value === null || value === undefined) return <span className="text-muted-foreground">null</span>
  if (col.type === "bool") return <span>{value ? "✓" : "✗"}</span>
  if (col.type === "timestamptz") {
    return <span className="whitespace-nowrap">{new Date(String(value)).toLocaleString()}</span>
  }
  const text = typeof value === "object" ? JSON.stringify(value) : String(value)
  if (text.length > LONG) {
    return (
      <span className="break-all">
        {expanded ? text : `${text.slice(0, LONG)}…`}{" "}
        <button type="button" className="text-primary text-xs underline" onClick={onToggle}>
          {expanded ? "收起" : "展开"}
        </button>
      </span>
    )
  }
  return <span className="break-all">{text}</span>
}

export default function Data() {
  const qc = useQueryClient()
  const [slug, setSlug] = useState("")
  const [table, setTable] = useState("")
  const [limit, setLimit] = useState<Limit>(20)
  const [offset, setOffset] = useState(0)
  const [filterCol, setFilterCol] = useState("")
  const [filterOp, setFilterOp] = useState<"eq" | "like">("eq")
  const [filterInput, setFilterInput] = useState("")
  const [applied, setApplied] = useState<RecordFilter | null>(null)
  const [confirmId, setConfirmId] = useState<number | null>(null)
  const [busy, setBusy] = useState(false)
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  const [msg, setMsg] = useState<{ kind: "ok" | "err"; text: string } | null>(null)

  const apps = useQuery({ queryKey: ["data-apps"], queryFn: api.listDataApps, retry: false })
  const tables = useQuery({
    queryKey: ["data-tables", slug],
    queryFn: () => api.listDataTables(slug),
    enabled: !!slug,
    retry: false,
  })
  const schema = useQuery({
    queryKey: ["data-schema", slug, table],
    queryFn: () => api.getTableSchema(slug, table),
    enabled: !!slug && !!table,
    retry: false,
  })
  const records = useQuery({
    queryKey: ["data-records", slug, table, limit, offset, applied ? `${applied.col}|${applied.op}|${applied.value}` : ""],
    queryFn: () => api.listRecords(slug, table, { limit, offset, filter: applied ?? undefined }),
    enabled: !!slug && !!table,
    retry: false,
  })

  useEffect(() => {
    if (!slug && apps.data?.items.length) setSlug(apps.data.items[0].slug)
  }, [apps.data, slug])
  useEffect(() => {
    if (!table && tables.data?.items.length) setTable(tables.data.items[0].table)
  }, [tables.data, table])

  const columns = schema.data?.columns ?? []
  const filterColType = columns.find((c) => c.name === filterCol)?.type
  const total = records.data?.total ?? 0
  const page = Math.floor(offset / limit) + 1
  const totalPages = Math.max(1, Math.ceil(total / limit))

  const pickApp = (v: string) => {
    setSlug(v)
    setTable("")
    setOffset(0)
    setApplied(null)
    setConfirmId(null)
    setMsg(null)
  }
  const pickTable = (v: string) => {
    setTable(v)
    setOffset(0)
    setApplied(null)
    setConfirmId(null)
    setMsg(null)
  }
  const applyFilter = () => {
    if (!filterCol || !filterInput.trim()) return
    setApplied({ col: filterCol, op: filterOp, value: filterInput.trim() })
    setOffset(0)
    setConfirmId(null)
  }
  const clearFilter = () => {
    setApplied(null)
    setFilterCol("")
    setFilterOp("eq")
    setFilterInput("")
    setOffset(0)
  }
  const doDelete = async (id: number) => {
    setBusy(true)
    try {
      await api.deleteRecord(slug, table, id)
      setMsg({ kind: "ok", text: `已删除记录 #${id}` })
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) setMsg({ kind: "err", text: "记录不存在" })
      else setMsg({ kind: "err", text: e instanceof Error ? e.message : "删除失败" })
    } finally {
      setBusy(false)
      setConfirmId(null)
      void qc.invalidateQueries({ queryKey: ["data-records", slug, table] })
      void qc.invalidateQueries({ queryKey: ["data-tables", slug] })
    }
  }

  return (
    <div className="mx-auto flex max-w-5xl flex-col gap-6 p-8">
      <Card>
        <CardHeader>
          <CardTitle>数据管理</CardTitle>
          <CardDescription>浏览应用数据表（只读）并按主键删除单条记录；仅应用负责人或管理员可操作，删除会记录审计。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {apps.isLoading && <p className="text-muted-foreground text-sm">加载中…</p>}
          {apps.isError && <p className="text-destructive text-sm">应用清单加载失败。</p>}
          {apps.isSuccess && apps.data.items.length === 0 && (
            <p className="text-muted-foreground text-sm">暂无可管理的应用（仅应用负责人或管理员可管理数据）。</p>
          )}
          {apps.isSuccess && apps.data.items.length > 0 && (
            <div className="flex flex-wrap items-end gap-4">
              <div className="flex flex-col gap-2">
                <label className="text-sm font-medium" htmlFor="data-app">
                  应用
                </label>
                <select
                  id="data-app"
                  className="border-input bg-background h-9 rounded-md border px-3 text-sm"
                  value={slug}
                  onChange={(e) => pickApp(e.target.value)}
                >
                  {apps.data.items.map((a) => (
                    <option key={a.slug} value={a.slug}>
                      {a.display_name}（{a.slug}）
                    </option>
                  ))}
                </select>
              </div>
              <div className="flex flex-col gap-2">
                <label className="text-sm font-medium" htmlFor="data-table">
                  数据表
                </label>
                <select
                  id="data-table"
                  className="border-input bg-background h-9 rounded-md border px-3 text-sm"
                  value={table}
                  onChange={(e) => pickTable(e.target.value)}
                >
                  {(tables.data?.items ?? []).map((t) => (
                    <option key={t.table} value={t.table}>
                      {t.table}（{t.rows} 条）
                    </option>
                  ))}
                </select>
              </div>
            </div>
          )}

          {tables.isError && <p className="text-destructive text-sm">无权管理该应用数据。</p>}
          {tables.isSuccess && tables.data.items.length === 0 && (
            <p className="text-muted-foreground text-sm">该应用还没有数据表。</p>
          )}

          {slug && table && schema.isSuccess && (
            <p className="text-muted-foreground text-xs">
              列结构：{columns.map((c) => `${c.name}:${c.type}`).join(" · ")}
            </p>
          )}

          {slug && table && schema.isSuccess && (
            <form
              className="flex flex-wrap items-end gap-2"
              onSubmit={(e) => {
                e.preventDefault()
                applyFilter()
              }}
            >
              <div className="flex flex-col gap-2">
                <label className="text-sm font-medium" htmlFor="filter-col">
                  过滤列
                </label>
                <select
                  id="filter-col"
                  className="border-input bg-background h-9 rounded-md border px-3 text-sm"
                  value={filterCol}
                  onChange={(e) => {
                    const v = e.target.value
                    setFilterCol(v)
                    const t = columns.find((c) => c.name === v)?.type
                    if (filterOp === "like" && t !== "text") setFilterOp("eq")
                  }}
                >
                  <option value="">选择列</option>
                  {columns.map((c) => (
                    <option key={c.name} value={c.name}>
                      {c.name}
                    </option>
                  ))}
                </select>
              </div>
              <div className="flex flex-col gap-2">
                <label className="text-sm font-medium" htmlFor="filter-op">
                  匹配方式
                </label>
                <select
                  id="filter-op"
                  className="border-input bg-background h-9 rounded-md border px-3 text-sm"
                  value={filterOp}
                  onChange={(e) => setFilterOp(e.target.value as "eq" | "like")}
                >
                  <option value="eq">精确（eq）</option>
                  {filterColType === "text" && <option value="like">包含（like）</option>}
                </select>
              </div>
              <div className="flex flex-col gap-2">
                <label className="text-sm font-medium" htmlFor="filter-value">
                  过滤值
                </label>
                <Input
                  id="filter-value"
                  placeholder="输入过滤值"
                  value={filterInput}
                  onChange={(e) => setFilterInput(e.target.value)}
                />
              </div>
              <Button type="submit" variant="outline" disabled={!filterCol || !filterInput.trim()}>
                过滤
              </Button>
              {applied && (
                <Button type="button" variant="ghost" onClick={clearFilter}>
                  清除过滤
                </Button>
              )}
            </form>
          )}

          {msg && (
            <p className={msg.kind === "ok" ? "text-sm text-green-700" : "text-destructive text-sm"}>{msg.text}</p>
          )}

          {records.isLoading && <p className="text-muted-foreground text-sm">加载中…</p>}
          {records.isError && <p className="text-destructive text-sm">记录加载失败（无权管理该应用或表不存在）。</p>}
          {records.isSuccess && total === 0 && <p className="text-muted-foreground text-sm">无匹配记录。</p>}
          {records.isSuccess && total > 0 && (
            <>
              <Table>
                <TableHeader>
                  <TableRow>
                    {columns.map((c) => (
                      <TableHead key={c.name}>{c.name}</TableHead>
                    ))}
                    <TableHead>操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(records.data?.rows ?? []).map((row) => {
                    const id = Number(row.id)
                    return (
                      <TableRow key={id}>
                        {columns.map((c) => {
                          const key = `${id}:${c.name}`
                          return (
                            <TableCell key={c.name}>
                              <Cell
                                value={row[c.name]}
                                col={c}
                                expanded={!!expanded[key]}
                                onToggle={() => setExpanded((m) => ({ ...m, [key]: !m[key] }))}
                              />
                            </TableCell>
                          )
                        })}
                        <TableCell className="whitespace-nowrap">
                          {confirmId === id ? (
                            <span className="flex gap-2">
                              <Button size="sm" variant="destructive" disabled={busy} onClick={() => void doDelete(id)}>
                                确认删除
                              </Button>
                              <Button size="sm" variant="outline" disabled={busy} onClick={() => setConfirmId(null)}>
                                取消
                              </Button>
                            </span>
                          ) : (
                            <Button size="sm" variant="outline" onClick={() => setConfirmId(id)}>
                              删除
                            </Button>
                          )}
                        </TableCell>
                      </TableRow>
                    )
                  })}
                </TableBody>
              </Table>
              <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
                <span className="text-muted-foreground">
                  共 {total} 条 · 第 {page}/{totalPages} 页
                </span>
                <div className="flex items-center gap-2">
                  <label className="text-sm" htmlFor="page-limit">
                    每页
                  </label>
                  <select
                    id="page-limit"
                    className="border-input bg-background h-9 rounded-md border px-3 text-sm"
                    value={limit}
                    onChange={(e) => {
                      setLimit(Number(e.target.value) as Limit)
                      setOffset(0)
                    }}
                  >
                    {LIMITS.map((n) => (
                      <option key={n} value={n}>
                        {n}
                      </option>
                    ))}
                  </select>
                  <Button variant="outline" size="sm" disabled={offset <= 0} onClick={() => setOffset(Math.max(0, offset - limit))}>
                    上一页
                  </Button>
                  <Button variant="outline" size="sm" disabled={page >= totalPages} onClick={() => setOffset(offset + limit)}>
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
