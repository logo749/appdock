#!/usr/bin/env bash
# AppDock 离线安装器（T029 定稿）。
# 用法：
#   install.sh --check                 环境与物料预检（缺物料即失败）
#   install.sh                         完整安装（root + systemd，生产路径）
#   install.sh --no-service            完整安装但不用 systemd/useradd（当前用户直接起进程，
#                                      供非 root 开发机/容器干净目录演练；PID 落 run/）
#   install.sh --stop                  停止 --no-service 模式起的服务
# 可覆盖 env：
#   APPDOCK_PREFIX（默认 /opt/appdock）  APPDOCK_PORTS（默认 "8080 3000 5433"：平台/PostgREST/PG）
#   APPDOCK_PUBLIC_URL（默认 http://<本机首个IP>:<平台端口>，生产建议设为内网域名）
# 离线约束：全程不访问网络；物料见 deploy/offline-manifest.md。
set -euo pipefail

PREFIX=${APPDOCK_PREFIX:-/opt/appdock}
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
OFFLINE_DIR="${REPO_DIR}/offline"
read -r PLATFORM_PORT PGREST_PORT PG_PORT <<< "${APPDOCK_PORTS:-8080 3000 5433}"
MODE=${1:-install}

log()  { printf '[install] %s\n' "$*"; }
warn() { printf '[install] WARN: %s\n' "$*"; }
fail() { printf '[install] FAIL: %s\n' "$*" >&2; exit 1; }

port_busy() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }

check_env() {
  [ "$(uname -s)" = "Linux" ]  || fail "仅支持 Linux"
  [ "$(uname -m)" = "x86_64" ] || fail "M1 仅支持 x86_64"
  command -v curl >/dev/null 2>&1 || fail "需要 curl（健康检查）"
  command -v tar >/dev/null 2>&1 || fail "需要 tar"
  if [ "$MODE" = "install" ]; then
    command -v systemctl >/dev/null 2>&1 || fail "需要 systemd（非 systemd 环境用 --no-service）"
    [ "$(id -u)" = "0" ] || fail "完整安装需 root（创建 appdock 系统用户与 systemd unit）；演练请用 --no-service"
  fi
  local p
  for p in $PLATFORM_PORT $PGREST_PORT $PG_PORT; do
    if port_busy "$p"; then fail "端口 $p 已被占用"; fi
  done
  log "环境预检通过（Linux x86_64 / 端口 ${PLATFORM_PORT} ${PGREST_PORT} ${PG_PORT} 空闲）"
}

check_materials() {
  local required=(
    "pg17/bin/postgres"
    "pg17/bin/initdb"
    "pg17/bin/pg_ctl"
    "postgrest"
  )
  local f
  for f in "${required[@]}"; do
    [ -e "${OFFLINE_DIR}/${f}" ] || fail "缺少物料 offline/${f}（见 deploy/offline-manifest.md）"
  done
  [ -x "${REPO_DIR}/bin/appdock" ] || fail "缺少 bin/appdock（开发机 make build 产物，随包交付）"
  log "离线物料齐备"
}

rand_hex() { head -c "$1" /dev/urandom | od -An -tx1 | tr -d ' \n'; }

layout() {
  mkdir -p "${PREFIX}"/{bin,pg,etc,run,data/pg,data/apps}
  cp "${REPO_DIR}/bin/appdock" "${PREFIX}/bin/appdock"
  cp "${OFFLINE_DIR}/postgrest" "${PREFIX}/bin/postgrest"
  chmod +x "${PREFIX}/bin/appdock" "${PREFIX}/bin/postgrest"
  cp -a "${OFFLINE_DIR}/pg17/." "${PREFIX}/pg/"
  log "物料落位 ${PREFIX}"
}

gen_config() {
  if [ -f "${PREFIX}/etc/appdock.env" ]; then
    log "沿用已有 etc/appdock.env（不重置密钥/初始密码）"
  else
    local jwt admin_pw public_url ip
    jwt=$(rand_hex 32)          # 64 hex ≥32 字符
    admin_pw="adk-$(rand_hex 12)" # 28 字符 ≥10
    ip=$(hostname -I 2>/dev/null | awk '{print $1}')
    public_url=${APPDOCK_PUBLIC_URL:-"http://${ip:-127.0.0.1}:${PLATFORM_PORT}"}
    cat > "${PREFIX}/etc/appdock.env" <<EOF
APPDOCK_LISTEN=0.0.0.0:${PLATFORM_PORT}
APPDOCK_DATA_DIR=${PREFIX}/data/apps
APPDOCK_DATABASE_URL=postgres://appdock_admin@127.0.0.1:${PG_PORT}/postgres?sslmode=disable
APPDOCK_POSTGREST_URL=http://127.0.0.1:${PGREST_PORT}
APPDOCK_JWT_SECRET=${jwt}
APPDOCK_PUBLIC_URL=${public_url}
# 初始管理员密码：仅用户表为空时首次启动生效（首登强制改密），改密后可删除本行
APPDOCK_INITIAL_ADMIN_PASSWORD=${admin_pw}
EOF
    chmod 600 "${PREFIX}/etc/appdock.env"
    log "已生成 etc/appdock.env（JWT 密钥 + 初始管理员密码，权限 600）"
  fi
  # PostgREST：authenticator 免密（PG 仅回环 + trust，见 quickstart 安全说明），jwt-secret 与平台共享
  local jwt
  jwt=$(grep '^APPDOCK_JWT_SECRET=' "${PREFIX}/etc/appdock.env" | cut -d= -f2)
  sed -e "s|CHANGE_ME_JWT_SECRET_AT_LEAST_32_CHARS|${jwt}|" \
      -e "s|127.0.0.1:5433|127.0.0.1:${PG_PORT}|" \
      -e "s|server-port = 3000|server-port = ${PGREST_PORT}|" \
      "${SCRIPT_DIR}/postgrest.conf" > "${PREFIX}/etc/postgrest.conf"
  chmod 600 "${PREFIX}/etc/postgrest.conf"
}

init_db() {
  if [ -f "${PREFIX}/data/pg/PG_VERSION" ]; then
    log "PGDATA 已存在，跳过 initdb"
    return
  fi
  # zonky 精简包无 psql/createdb：直接使用 initdb 自带的 postgres 维护库，
  # 平台对象全部在 platform schema 与应用 app_% schema 内，不另建库。
  local cmd=("${PREFIX}/pg/bin/initdb" -D "${PREFIX}/data/pg" -U appdock_admin --auth=trust -E UTF8 --locale=C)
  if [ "$MODE" = "install" ]; then
    su -s /bin/bash appdock -c "$(printf '%q ' "${cmd[@]}")"
  else
    "${cmd[@]}"
  fi
  log "initdb 完成（超级用户 appdock_admin，仅回环 trust）"
}

wait_health() {
  local i
  for i in $(seq 1 60); do
    if curl -sf "http://127.0.0.1:${PLATFORM_PORT}/api/health" >/dev/null 2>&1; then
      log "平台健康检查通过"
      return 0
    fi
    sleep 1
  done
  fail "平台 60s 未就绪（查看 ${PREFIX}/run/appdock.log 或 journalctl -u appdock）"
}

start_systemd() {
  id appdock >/dev/null 2>&1 || useradd --system --home-dir "${PREFIX}" --shell /usr/sbin/nologin appdock
  chown -R appdock:appdock "${PREFIX}"
  # unit 安装为 appdock- 前缀名，避免与发行版 postgresql.service 冲突；路径按 PREFIX 替换。
  local u
  for u in postgresql postgrest appdock; do
    sed -e "s|/opt/appdock|${PREFIX}|g" \
        -e 's|postgresql\.service|appdock-postgresql.service|g' \
        -e 's|postgrest\.service|appdock-postgrest.service|g' \
        -e "s|-p 5433|-p ${PG_PORT}|" \
        "${SCRIPT_DIR}/${u}.service" > "/etc/systemd/system/appdock-${u}.service"
  done
  systemctl daemon-reload
  systemctl enable --now appdock-postgresql.service
  systemctl enable --now appdock.service   # 启动即执行迁移（幂等创建 authenticator/platform schema）
  wait_health
  systemctl enable --now appdock-postgrest.service
  log "systemd 服务已启用：appdock-postgresql / appdock / appdock-postgrest"
}

start_noservice() {
  "${PREFIX}/pg/bin/pg_ctl" -D "${PREFIX}/data/pg" \
    -o "-p ${PG_PORT} -h 127.0.0.1 -k /tmp" -l "${PREFIX}/run/pg.log" start
  (
    set -a; . "${PREFIX}/etc/appdock.env"; set +a
    nohup "${PREFIX}/bin/appdock" > "${PREFIX}/run/appdock.log" 2>&1 &
    echo $! > "${PREFIX}/run/appdock.pid"
  )
  wait_health
  nohup "${PREFIX}/bin/postgrest" "${PREFIX}/etc/postgrest.conf" > "${PREFIX}/run/postgrest.log" 2>&1 &
  echo $! > "${PREFIX}/run/postgrest.pid"
  local i code
  for i in $(seq 1 30); do
    code=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:${PGREST_PORT}/" 2>/dev/null || true)
    if [ -n "$code" ] && [ "$code" != "000" ]; then break; fi
    sleep 1
  done
  [ "${code:-000}" != "000" ] || fail "PostgREST 未就绪（${PREFIX}/run/postgrest.log）"
  log "no-service 模式已启动（PID 落 ${PREFIX}/run/，停止用 install.sh --stop）"
}

stop_noservice() {
  local f
  for f in appdock postgrest; do
    if [ -f "${PREFIX}/run/${f}.pid" ]; then
      kill -TERM "$(cat "${PREFIX}/run/${f}.pid")" 2>/dev/null || true
      rm -f "${PREFIX}/run/${f}.pid"
    fi
  done
  if [ -f "${PREFIX}/data/pg/postmaster.pid" ]; then
    "${PREFIX}/pg/bin/pg_ctl" -D "${PREFIX}/data/pg" -m fast stop || true
  fi
  log "已停止"
}

summary() {
  local pw
  pw=$(grep '^APPDOCK_INITIAL_ADMIN_PASSWORD=' "${PREFIX}/etc/appdock.env" | cut -d= -f2 || true)
  echo "------------------------------------------------------------"
  log "安装完成"
  log "门户地址：$(grep '^APPDOCK_PUBLIC_URL=' "${PREFIX}/etc/appdock.env" | cut -d= -f2)"
  if [ -n "$pw" ]; then
    log "初始管理员：admin / ${pw}（首次登录强制改密；改密后请删除 env 中该行）"
  fi
  log "下一步：管理员登录→建号→开发者门户下载接入包→OpenCode 按 skill/SKILL.md 开发发布（docs/quickstart.md）"
  echo "------------------------------------------------------------"
}

case "$MODE" in
  --check)
    check_env
    check_materials
    log "预检完成"
    ;;
  install|--no-service)
    if [ "$MODE" = "--no-service" ]; then MODE=noservice; fi
    check_env
    check_materials
    layout
    gen_config
    if [ "$MODE" = "install" ]; then
      id appdock >/dev/null 2>&1 || useradd --system --home-dir "${PREFIX}" --shell /usr/sbin/nologin appdock
      chown -R appdock:appdock "${PREFIX}"
    fi
    init_db
    if [ "$MODE" = "install" ]; then start_systemd; else start_noservice; fi
    summary
    ;;
  --stop)
    stop_noservice
    ;;
  *)
    echo "用法: install.sh [--check | --no-service | --stop]（无参数=完整安装，需 root+systemd）"
    exit 1
    ;;
esac
