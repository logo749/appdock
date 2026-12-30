#!/usr/bin/env bash
# AppDock 离线安装器。
# T004：预检骨架（--check）；T029 补全安装逻辑（initdb/建库/迁移/生成密钥/起服务/初始管理员）。
set -euo pipefail

PREFIX=${APPDOCK_PREFIX:-/opt/appdock}
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
OFFLINE_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)/offline"

log()  { printf '[install] %s\n' "$*"; }
warn() { printf '[install] WARN: %s\n' "$*"; }
fail() { printf '[install] FAIL: %s\n' "$*" >&2; exit 1; }

port_busy() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }

check_env() {
  [ "$(uname -s)" = "Linux" ]   || fail "仅支持 Linux"
  [ "$(uname -m)" = "x86_64" ]  || fail "M1 仅支持 x86_64"
  command -v systemctl >/dev/null 2>&1 || fail "需要 systemd"
  command -v curl >/dev/null 2>&1 || fail "需要 curl（健康检查）"
  command -v tar >/dev/null 2>&1 || fail "需要 tar"
  local ports=${APPDOCK_PORTS:-"8080 3000 5433"}
  for p in $ports; do
    if port_busy "$p"; then fail "端口 $p 已被占用"; fi
  done
  log "环境预检通过（Linux x86_64 / systemd / 端口 ${ports} 空闲）"
}

check_materials() {
  local missing=0
  # 必需物料（相对 offline/ 目录）；T029 起缺失即失败，当前仅告警
  local required=(
    "pg17/bin/postgres"
    "pg17/bin/initdb"
    "pg17/bin/pg_ctl"
    "postgrest"
  )
  for f in "${required[@]}"; do
    if [ ! -e "${OFFLINE_DIR}/${f}" ]; then
      warn "缺少物料 offline/${f}（见 deploy/offline-manifest.md）"
      missing=1
    fi
  done
  if [ "$missing" = "0" ]; then
    log "离线物料齐备"
  else
    warn "物料不全：按 deploy/offline-manifest.md 补齐后重试"
  fi
}

case "${1:-}" in
  --check)
    check_env
    check_materials
    log "预检完成（完整安装逻辑在 T029 实现）"
    ;;
  *)
    echo "用法: install.sh --check    # 环境与物料预检"
    echo "完整安装（initdb/迁移/起服务/初始管理员）将在 T029 提供。"
    exit 1
    ;;
esac
