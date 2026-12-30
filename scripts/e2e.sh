#!/usr/bin/env bash
# AppDock E2E 验证脚本。当前：构建→启动→健康检查→门户内嵌→SPA回退→/mcp鉴权→优雅退出。
# T025 扩展为完整业务闭环（建号→建应用→建表→发布→门户→数据→回滚）。
set -euo pipefail
cd "$(dirname "$0")/.."
GO=${GO:-go}

echo "[e2e] 构建"
$GO build -trimpath -o bin/appdock ./cmd/appdock

PORT=${APPDOCK_E2E_PORT:-}
if [ -z "$PORT" ]; then
  for p in $(seq 18080 18110); do
    if ! (exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null; then PORT=$p; break; fi
  done
fi
[ -n "$PORT" ] || { echo "[e2e] FAIL: 找不到空闲端口"; exit 1; }
APPDOCK_LISTEN="127.0.0.1:${PORT}" ./bin/appdock &
PID=$!
cleanup() { kill -TERM "$PID" 2>/dev/null || true; wait "$PID" 2>/dev/null || true; }
trap cleanup EXIT

echo "[e2e] 等待服务就绪 (port ${PORT})"
ready=0
for _ in $(seq 1 50); do
  if curl -sf "http://127.0.0.1:${PORT}/api/health" >/dev/null 2>&1; then ready=1; break; fi
  sleep 0.2
done
[ "$ready" = "1" ] || { echo "[e2e] FAIL: 服务未就绪"; exit 1; }

RESP=$(curl -sf "http://127.0.0.1:${PORT}/api/health")
echo "[e2e] /api/health -> ${RESP}"
echo "$RESP" | grep -q '"status":"ok"' || { echo "[e2e] FAIL: 健康检查响应异常"; exit 1; }

HTML=$(curl -sf "http://127.0.0.1:${PORT}/")
echo "$HTML" | grep -q "AppDock" || { echo "[e2e] FAIL: 门户首页未返回 AppDock 页面"; exit 1; }
echo "[e2e] 门户首页 OK（go:embed）"
SPA=$(curl -sf "http://127.0.0.1:${PORT}/login")
echo "$SPA" | grep -q "AppDock" || { echo "[e2e] FAIL: SPA 路由回退失败"; exit 1; }
echo "[e2e] SPA 回退 OK（/login）"

MCP_CODE=$(curl -s -o /dev/null -w "%{http_code}" -X POST "http://127.0.0.1:${PORT}/mcp" -H "Content-Type: application/json" -d '{}')
[ "$MCP_CODE" = "401" ] || { echo "[e2e] FAIL: /mcp 未认证应 401，实际 ${MCP_CODE}"; exit 1; }
echo "[e2e] /mcp 未认证 401 OK"

echo "[e2e] 优雅退出验证 (SIGTERM)"
kill -TERM "$PID"
wait "$PID"
trap - EXIT
echo "[e2e] PASS: 冒烟闭环（构建/启动/健康检查/门户内嵌/SPA回退/优雅退出）"
