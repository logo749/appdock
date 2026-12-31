#!/usr/bin/env bash
# AppDock E2E 完整闭环（T025 US4 + T026 US5 回滚 + T027 US6 下架/审计 + T028 日志/水位 + 002 M2 数据管理）。
# 流程：构建→清场→起 PostgREST+appdock→建号登录→双用户双应用→建表→MCP 上传发布→
#       门户列表元信息→静态托管→MCP 数据 CRUD→数据 token /rest CRUD→跨应用拒绝→
#       网页通道发布→SPA/bundle→回滚闭环（MCP+REST，v1→v2→v1→v2）→
#       下架/重新上架+审计查询→get_logs/磁盘水位→优雅退出。
# 前置：开发机 PG 在跑（APPDOCK_TEST_DSN）、offline/postgrest 物料、Go、python3、curl。
# 注意：登录限速 5 次/分钟/IP，本脚本登录 3 次；连续两次运行请间隔 ≥1 分钟。
set -u
cd "$(dirname "$0")/.."
GO=${GO:-go}
DSN=${APPDOCK_TEST_DSN:-}
[ -n "$DSN" ] || { echo "[e2e] FAIL: 需设置 APPDOCK_TEST_DSN（测试 PG）"; exit 1; }
[ -x offline/postgrest ] || { echo "[e2e] FAIL: 缺 offline/postgrest 物料"; exit 1; }

PASS=0; FAIL=0
ok(){ PASS=$((PASS+1)); echo "[e2e] PASS: $1"; }
bad(){ FAIL=$((FAIL+1)); echo "[e2e] FAIL: $1 -- $2"; }

free_port(){ # $1=起始 $2=结束
  local p
  for p in $(seq "$1" "$2"); do
    if ! (exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null; then echo "$p"; return 0; fi
  done
  return 1
}
jget(){ python3 -c "import sys,json;print(json.load(sys.stdin)$1)" 2>/dev/null; }

PORT=$(free_port 18080 18110) || { echo "[e2e] FAIL: 无空闲 appdock 端口"; exit 1; }
PPORT=$(free_port 13100 13130) || { echo "[e2e] FAIL: 无空闲 PostgREST 端口"; exit 1; }
BASE="http://127.0.0.1:${PORT}"
SECRET='e2e-secret-0123456789abcdef0123456789'
DATA=$(mktemp -d /tmp/appdock-e2e-XXXXXX)
CONF="$DATA/postgrest.conf"
ADK_PID=""; PGRST_PID=""
cleanup(){
  [ -n "$ADK_PID" ] && kill -TERM "$ADK_PID" 2>/dev/null
  [ -n "$PGRST_PID" ] && kill -TERM "$PGRST_PID" 2>/dev/null
  wait 2>/dev/null
  rm -rf "$DATA"
}
trap cleanup EXIT

echo "[e2e] 构建"
$GO build -trimpath -o bin/appdock ./cmd/appdock || { echo "[e2e] FAIL: 构建失败"; exit 1; }

echo "[e2e] 清场测试库（tmpe2e）"
DSN="$DSN" $GO run ./tmpe2e || { echo "[e2e] FAIL: 清场失败"; exit 1; }

# PostgREST：authenticator 免密（测试 pg_hba trust），jwt-secret 与 appdock 共享
PGURI=$(DSN="$DSN" python3 -c "
import os,urllib.parse as u
p=u.urlsplit(os.environ['DSN'])
net='authenticator@'+p.hostname+(':'+str(p.port) if p.port else '')
print(u.urlunsplit(p._replace(netloc=net)))
")
cat > "$CONF" <<EOF
db-uri = "$PGURI"
db-schemas = "platform_empty"
db-pre-config = "platform.postgrest_pre_config"
jwt-secret = "$SECRET"
server-host = "127.0.0.1"
server-port = $PPORT
EOF
./offline/postgrest "$CONF" > "$DATA/postgrest.log" 2>&1 &
PGRST_PID=$!
APPDOCK_LISTEN="127.0.0.1:${PORT}" APPDOCK_DATABASE_URL="$DSN" APPDOCK_DATA_DIR="$DATA" \
APPDOCK_POSTGREST_URL="http://127.0.0.1:${PPORT}" APPDOCK_JWT_SECRET="$SECRET" \
APPDOCK_PUBLIC_URL="$BASE" APPDOCK_INITIAL_ADMIN_PASSWORD='e2e-initial-pw-1' \
  ./bin/appdock > "$DATA/appdock.log" 2>&1 &
ADK_PID=$!

ready=0
for _ in $(seq 1 50); do
  if curl -sf "$BASE/api/health" >/dev/null 2>&1; then ready=1; break; fi
  sleep 0.2
done
[ "$ready" = "1" ] || { echo "[e2e] FAIL: 服务未就绪"; cat "$DATA/appdock.log"; exit 1; }
pgrst_ready=0
for _ in $(seq 1 50); do
  # 匿名被拒（401 PGRST302）即代表进程已监听——接受任意 HTTP 响应码，仅排除连接失败 000。
  PC=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:${PPORT}/" 2>/dev/null)
  if [ -n "$PC" ] && [ "$PC" != "000" ]; then pgrst_ready=1; break; fi
  sleep 0.2
done
[ "$pgrst_ready" = "1" ] || { echo "[e2e] FAIL: PostgREST 未就绪"; cat "$DATA/postgrest.log"; exit 1; }
ok "health + PostgREST 就绪"

MCP_CODE=$(curl -s -o /dev/null -w "%{http_code}" -X POST "$BASE/mcp" -H "Content-Type: application/json" -d '{}')
[ "$MCP_CODE" = "401" ] && ok "/mcp 未认证 401" || bad "/mcp 未认证" "$MCP_CODE"

mcp(){ # $1=key $2=tool $3=arguments JSON
  curl -s -X POST "$BASE/mcp" -H "Authorization: Bearer $1" \
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"$2\",\"arguments\":$3}}" \
  | python3 -c "
import sys,json
raw=sys.stdin.read()
for line in raw.splitlines():
    if line.startswith('data:'):
        raw=line[5:].strip(); break
d=json.loads(raw); r=d.get('result',{})
sc=r.get('structuredContent')
if sc is None:
    print(json.dumps({'isError':r.get('isError',False),'text':r.get('content',[{}])[0].get('text','')}))
else:
    print(json.dumps({'isError':r.get('isError',False),'data':sc}))
"
}
mkzip(){ # $1=semver $2=name $3=out $4=html内容
  python3 -c "
import zipfile,json
m={'name':'$2','displayName':'E2E闭环应用','version':'$1','entry':'index.html','tables':['todos']}
with zipfile.ZipFile('$3','w',zipfile.ZIP_DEFLATED) as z:
    z.writestr('app.json',json.dumps(m,ensure_ascii=False))
    z.writestr('index.html','<!doctype html><title>$1</title><body>$4</body>')
    z.writestr('assets/app-e2e.js',\"console.log('e2e')\")
"
}
upload_put(){ # $1=key $2=zip $3=slug → upload_id
  local SZ; SZ=$(stat -c%s "$2")
  local R; R=$(mcp "$1" create_upload "{\"app\":\"$3\",\"size_bytes\":$SZ}")
  local URL; URL=$(echo "$R" | jget "['data']['upload_url']")
  local ID; ID=$(echo "$R" | jget "['data']['upload_id']")
  curl -s -o /dev/null -X PUT --data-binary @"$2" "$URL"
  echo "$ID"
}

# ---- 账号（登录共 3 次，限速内）----
TA=$(curl -s -X POST "$BASE/api/login" -H 'Content-Type: application/json' -d '{"username":"admin","password":"e2e-initial-pw-1"}' | jget "['token']")
curl -s -X POST "$BASE/api/change-password" -H "Authorization: Bearer $TA" -H 'Content-Type: application/json' -d '{"old_password":"e2e-initial-pw-1","new_password":"e2e-admin-pw-2"}' >/dev/null
curl -s -X POST "$BASE/api/users" -H "Authorization: Bearer $TA" -H 'Content-Type: application/json' -d '{"username":"e2edev1","role":"member","initial_password":"e2edev1-init-pw-1"}' >/dev/null
curl -s -X POST "$BASE/api/users" -H "Authorization: Bearer $TA" -H 'Content-Type: application/json' -d '{"username":"e2edev2","role":"member","initial_password":"e2edev2-init-pw-1"}' >/dev/null
T1=$(curl -s -X POST "$BASE/api/login" -H 'Content-Type: application/json' -d '{"username":"e2edev1","password":"e2edev1-init-pw-1"}' | jget "['token']")
curl -s -X POST "$BASE/api/change-password" -H "Authorization: Bearer $T1" -H 'Content-Type: application/json' -d '{"old_password":"e2edev1-init-pw-1","new_password":"e2edev1-pw-2"}' >/dev/null
T2=$(curl -s -X POST "$BASE/api/login" -H 'Content-Type: application/json' -d '{"username":"e2edev2","password":"e2edev2-init-pw-1"}' | jget "['token']")
curl -s -X POST "$BASE/api/change-password" -H "Authorization: Bearer $T2" -H 'Content-Type: application/json' -d '{"old_password":"e2edev2-init-pw-1","new_password":"e2edev2-pw-2"}' >/dev/null
K1=$(curl -s -X POST "$BASE/api/keys" -H "Authorization: Bearer $T1" -H 'Content-Type: application/json' -d '{"name":"e2e"}' | jget "['key']")
K2=$(curl -s -X POST "$BASE/api/keys" -H "Authorization: Bearer $T2" -H 'Content-Type: application/json' -d '{"name":"e2e"}' | jget "['key']")
[ -n "$K1" ] && [ -n "$K2" ] && ok "建号登录改密×3 + 双 key" || bad "账号准备" "K1=$K1 K2=$K2"

# ---- 双用户双应用 + 建表 ----
R=$(mcp "$K1" create_app '{"slug":"e2e-loop-a","display_name":"闭环应用A"}')
[ "$(echo "$R" | jget "['isError']")" = "False" ] && ok "dev1 create_app e2e-loop-a" || bad "create_app A" "$R"
R=$(mcp "$K2" create_app '{"slug":"e2e-loop-b","display_name":"闭环应用B"}')
[ "$(echo "$R" | jget "['isError']")" = "False" ] && ok "dev2 create_app e2e-loop-b" || bad "create_app B" "$R"
R=$(mcp "$K1" create_table '{"app":"e2e-loop-a","table":"todos","columns":[{"name":"title","type":"text"},{"name":"done","type":"bool","default":"false"}]}')
[ "$(echo "$R" | jget "['isError']")" = "False" ] && ok "A create_table todos" || bad "建表 A" "$R"
R=$(mcp "$K2" create_table '{"app":"e2e-loop-b","table":"todos","columns":[{"name":"title","type":"text"}]}')
[ "$(echo "$R" | jget "['isError']")" = "False" ] && ok "B create_table todos（同名表跨应用）" || bad "建表 B" "$R"

# ---- MCP 上传发布 A v1 ----
mkzip 1.0.0 e2e-loop-a "$DATA/a-v1.zip" "E2E-LOOP-A-V1"
ID=$(upload_put "$K1" "$DATA/a-v1.zip" e2e-loop-a)
R=$(mcp "$K1" publish_app "{\"app\":\"e2e-loop-a\",\"upload_id\":\"$ID\"}")
[ "$(echo "$R" | jget "['data']['version']")" = "1" ] && ok "MCP publish A v1" || bad "publish A" "$R"
curl -s "$BASE/apps/e2e-loop-a/" | grep -q "E2E-LOOP-A-V1" && ok "静态托管匿名可达 A v1" || bad "静态 A" "missing"

# ---- 门户列表元信息（US4）----
L=$(curl -s "$BASE/api/apps" -H "Authorization: Bearer $T2")
echo "$L" | python3 -c "
import sys,json
apps=json.load(sys.stdin)['apps']
a=[x for x in apps if x['slug']=='e2e-loop-a'][0]
b=[x for x in apps if x['slug']=='e2e-loop-b'][0]
assert a['status']=='published' and a['current_version']==1 and a['owner_name']=='e2edev1', a
assert b['status']=='draft' and b['owner_name']=='e2edev2', b
assert len(apps)==2, apps
" && ok "dev2 列表：published A（负责人 dev1）+ 本人 draft B" || bad "门户列表" "$L"

# ---- MCP 数据 CRUD（A）----
R=$(mcp "$K1" insert_records '{"app":"e2e-loop-a","table":"todos","rows":[{"title":"a1"},{"title":"a2"}]}')
[ "$(echo "$R" | jget "['data']['count']")" = "2" ] && ok "MCP insert A×2" || bad "insert A" "$R"
R=$(mcp "$K1" query_records '{"app":"e2e-loop-a","table":"todos","filter":[{"col":"title","op":"eq","value":"a1"}]}')
[ "$(echo "$R" | jget "['data']['returned']")" = "1" ] && ok "MCP query A 过滤" || bad "query A" "$R"
R=$(mcp "$K1" update_records '{"app":"e2e-loop-a","table":"todos","filter":[{"col":"title","op":"eq","value":"a1"}],"patch":{"done":true}}')
[ "$(echo "$R" | jget "['data']['affected']")" = "1" ] && ok "MCP update A" || bad "update A" "$R"
R=$(mcp "$K1" delete_records '{"app":"e2e-loop-a","table":"todos","filter":[{"col":"title","op":"eq","value":"a2"}]}')
[ "$(echo "$R" | jget "['data']['affected']")" = "1" ] && ok "MCP delete A" || bad "delete A" "$R"

# ---- 跨应用拒绝（SC-003）----
R=$(mcp "$K2" query_records '{"app":"e2e-loop-a","table":"todos"}')
[ "$(echo "$R" | jget "['isError']")" = "True" ] && echo "$R" | grep -q FORBIDDEN_APP && ok "MCP 他人应用数据工具拒绝 FORBIDDEN_APP" || bad "MCP 跨应用" "$R"
R=$(mcp "$K2" insert_records '{"app":"e2e-loop-b","table":"todos","rows":[{"title":"b1"}]}')
[ "$(echo "$R" | jget "['data']['count']")" = "1" ] && ok "MCP insert B×1（各自录数）" || bad "insert B" "$R"
DT_A=$(curl -s -X POST "$BASE/api/apps/e2e-loop-a/token" -H "Authorization: Bearer $T2" | jget "['token']")
[ -n "$DT_A" ] && ok "published A 全员换发数据 token（dev2）" || bad "token A" "empty"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/rest/todos?select=title" -H "Authorization: Bearer $DT_A" -H 'Accept-Profile: app_e2e-loop-b')
{ [ "$CODE" = "401" ] || [ "$CODE" = "403" ]; } && ok "A token 读 B schema 拒绝（$CODE，GRANT 硬隔离）" || bad "跨 schema" "$CODE"
ROWS=$(curl -s "$BASE/rest/todos?select=title&order=id" -H "Authorization: Bearer $DT_A" -H 'Accept-Profile: app_e2e-loop-a')
[ "$ROWS" = '[{"title":"a1"}]' ] && ok "A token 经 /rest 读 A：仅 a1（update/delete 后）" || bad "rest 读 A" "$ROWS"
DT_B=$(curl -s -X POST "$BASE/api/apps/e2e-loop-b/token" -H "Authorization: Bearer $T2" | jget "['token']")
ROWS=$(curl -s "$BASE/rest/todos?select=title" -H "Authorization: Bearer $DT_B" -H 'Accept-Profile: app_e2e-loop-b')
[ "$ROWS" = '[{"title":"b1"}]' ] && ok "B token 经 /rest 读 B：仅 b1（两应用数据互不可见）" || bad "rest 读 B" "$ROWS"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/rest/todos" -H 'Accept-Profile: app_e2e-loop-a')
[ "$CODE" = "401" ] && ok "匿名 /rest 拒绝 401" || bad "匿名 rest" "$CODE"

# ---- 网页通道发布 B（US3 回归）----
mkzip 1.0.0 e2e-loop-b "$DATA/b-v1.zip" "E2E-LOOP-B-V1"
CODE=$(curl -s -o "$DATA/b-pub.json" -w '%{http_code}' -X POST "$BASE/api/uploads" -H "Authorization: Bearer $T2" -F "app=e2e-loop-b" -F "file=@$DATA/b-v1.zip")
[ "$CODE" = "201" ] && [ "$(jget "['version']" < "$DATA/b-pub.json")" = "1" ] && ok "网页 multipart 发布 B 201 v1" || bad "multipart B" "$CODE $(cat "$DATA/b-pub.json")"
curl -s "$BASE/apps/e2e-loop-b/" | grep -q "E2E-LOOP-B-V1" && ok "静态托管 B 可达" || bad "静态 B" "missing"
CH=$(curl -s "$BASE/api/apps/e2e-loop-b/versions" -H "Authorization: Bearer $T2" | jget "['versions'][0]['channel']")
[ "$CH" = "web" ] && ok "B versions channel=web" || bad "channel B" "$CH"

# ---- 门户 SPA 与 bundle ----
for P in "/" "/view/e2e-loop-a" "/publish" "/versions"; do
  CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE$P")
  [ "$CODE" = "200" ] && ok "SPA 回退 $P" || bad "SPA $P" "$CODE"
done
JS=$(curl -s "$BASE/" | grep -o '/assets/index-[^"]*\.js' | head -1)
curl -s "$BASE$JS" > "$DATA/bundle.js"
grep -q "应用码头" "$DATA/bundle.js" && grep -q "appdock:token" "$DATA/bundle.js" && ok "bundle 含主页与握手协议" || bad "bundle" "missing"

# ---- 暂存零残留 ----
N=$(find "$DATA/uploads" -name '*.zip' 2>/dev/null | wc -l)
[ "$N" = "0" ] && ok "暂存包已消费" || bad "暂存残留" "$N"

# ---- T026 回滚闭环（US5：v1→v2→回滚 v1，软链切换秒级生效；审计落库由 Go 测试覆盖）----
mkzip 2.0.0 e2e-loop-a "$DATA/a-v2.zip" "E2E-LOOP-A-V2"
ID=$(upload_put "$K1" "$DATA/a-v2.zip" e2e-loop-a)
R=$(mcp "$K1" publish_app "{\"app\":\"e2e-loop-a\",\"upload_id\":\"$ID\"}")
[ "$(echo "$R" | jget "['data']['version']")" = "2" ] && ok "MCP publish A v2" || bad "publish A v2" "$R"
curl -s "$BASE/apps/e2e-loop-a/" | grep -q "E2E-LOOP-A-V2" && ok "静态托管 A v2 生效" || bad "静态 A v2" "missing"
R=$(mcp "$K1" rollback_app '{"app":"e2e-loop-a","version":1}')
[ "$(echo "$R" | jget "['data']['current_version']")" = "1" ] && ok "MCP rollback_app A→v1" || bad "rollback A" "$R"
curl -s "$BASE/apps/e2e-loop-a/" | grep -q "E2E-LOOP-A-V1" && ok "回滚后静态托管恢复 v1（≤10s）" || bad "静态回滚" "missing"
CUR=$(curl -s "$BASE/api/apps/e2e-loop-a/versions" -H "Authorization: Bearer $T1" | python3 -c "import sys,json;vs=json.load(sys.stdin)['versions'];print([v['version'] for v in vs if v['is_current']][0])")
[ "$CUR" = "1" ] && ok "versions is_current=1" || bad "is_current" "$CUR"
R=$(mcp "$K2" rollback_app '{"app":"e2e-loop-a","version":2}')
[ "$(echo "$R" | jget "['isError']")" = "True" ] && echo "$R" | grep -q "FORBIDDEN_APP" && ok "他人回滚拒绝 FORBIDDEN_APP" || bad "他人回滚" "$R"
R=$(mcp "$K1" rollback_app '{"app":"e2e-loop-a","version":99}')
[ "$(echo "$R" | jget "['isError']")" = "True" ] && echo "$R" | grep -q "NOT_FOUND" && ok "不存在版本 NOT_FOUND" || bad "rollback 99" "$R"
CODE=$(curl -s -o "$DATA/rb.json" -w '%{http_code}' -X POST "$BASE/api/apps/e2e-loop-a/rollback" -H "Authorization: Bearer $T1" -H 'Content-Type: application/json' -d '{"version":2}')
[ "$CODE" = "200" ] && [ "$(jget "['current_version']" < "$DATA/rb.json")" = "2" ] && ok "REST rollback A→v2" || bad "REST rollback" "$CODE $(cat "$DATA/rb.json")"
curl -s "$BASE/apps/e2e-loop-a/" | grep -q "E2E-LOOP-A-V2" && ok "REST 回滚后静态托管 v2" || bad "静态 REST 回滚" "missing"
N=$(find "$DATA/uploads" -name '*.zip' 2>/dev/null | wc -l)
[ "$N" = "0" ] && ok "回滚段暂存零残留" || bad "回滚段暂存残留" "$N"

# ---- T027 下架/重新上架 + 审计（US6：数据保留、可见性收紧、审计可查）----
CODE=$(curl -s -o "$DATA/unpub.json" -w '%{http_code}' -X POST "$BASE/api/apps/e2e-loop-a/unpublish" -H "Authorization: Bearer $T1")
[ "$CODE" = "200" ] && [ "$(jget "['status']" < "$DATA/unpub.json")" = "unpublished" ] && ok "owner 下架 A 200 status=unpublished" || bad "下架 A" "$CODE $(cat "$DATA/unpub.json")"
L=$(curl -s "$BASE/api/apps" -H "Authorization: Bearer $T2")
echo "$L" | python3 -c "
import sys,json
apps=json.load(sys.stdin)['apps']
assert not any(x['slug']=='e2e-loop-a' for x in apps), apps
" && ok "下架后他人列表不再展示 A" || bad "下架可见性" "$L"
L=$(curl -s "$BASE/api/apps?mine=1" -H "Authorization: Bearer $T1")
echo "$L" | python3 -c "
import sys,json
apps=json.load(sys.stdin)['apps']
assert any(x['slug']=='e2e-loop-a' and x['status']=='unpublished' for x in apps), apps
" && ok "owner 仍可见已下架 A" || bad "owner 可见性" "$L"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/apps/e2e-loop-a/versions" -H "Authorization: Bearer $T1")
[ "$CODE" = "200" ] && ok "下架后版本数据保留" || bad "版本保留" "$CODE"
CODE=$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/apps/e2e-loop-a/token" -H "Authorization: Bearer $T2")
[ "$CODE" = "404" ] && ok "下架后非 owner 换发数据 token 404（门禁收紧）" || bad "下架 token 门禁" "$CODE"
CODE=$(curl -s -o "$DATA/repub.json" -w '%{http_code}' -X POST "$BASE/api/apps/e2e-loop-a/publish" -H "Authorization: Bearer $T1")
[ "$CODE" = "200" ] && [ "$(jget "['status']" < "$DATA/repub.json")" = "published" ] && ok "重新上架 A 200 status=published" || bad "上架 A" "$CODE $(cat "$DATA/repub.json")"
L=$(curl -s "$BASE/api/apps" -H "Authorization: Bearer $T2")
echo "$L" | python3 -c "
import sys,json
apps=json.load(sys.stdin)['apps']
assert any(x['slug']=='e2e-loop-a' for x in apps), apps
" && ok "重新上架后他人列表恢复 A" || bad "上架可见性" "$L"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/audit" -H "Authorization: Bearer $T1")
[ "$CODE" = "403" ] && ok "member 查审计 403" || bad "审计 member" "$CODE"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/audit")
[ "$CODE" = "401" ] && ok "匿名查审计 401" || bad "审计匿名" "$CODE"
A=$(curl -s "$BASE/api/audit?action=app.unpublish&actor=e2edev1" -H "Authorization: Bearer $TA")
echo "$A" | python3 -c "
import sys,json
d=json.load(sys.stdin)
assert d['total']==1, d
r=d['items'][0]
assert r['action']=='app.unpublish' and r['actor_name']=='e2edev1' and r['result']=='ok' and r['object_id']=='e2e-loop-a', r
" && ok "admin 审计 action+actor 过滤：下架记录恰 1 条且操作人已解析" || bad "审计过滤" "$A"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/audit?page=0" -H "Authorization: Bearer $TA")
[ "$CODE" = "400" ] && ok "审计 page=0 返回 400" || bad "审计 page=0" "$CODE"

# ---- T028 get_logs + 磁盘水位（debug：本人发布日志可查、门禁、health 水位）----
R=$(mcp "$K1" get_logs '{"app":"e2e-loop-a","kind":"publish"}')
echo "$R" | python3 -c "
import sys,json
d=json.load(sys.stdin)
assert not d['isError'], d
es=d['data']['entries']
acts={e['event'] for e in es}
assert 'app.publish' in acts and 'app.rollback' in acts, acts
assert all(e['detail']['app']=='e2e-loop-a' for e in es), es
assert all(set(e)>= {'ts','level','event','detail'} for e in es), es
" && ok "get_logs publish：A 发布+回滚日志可查且结构符合契约" || bad "get_logs publish" "$R"
R=$(mcp "$K1" get_logs '{"app":"e2e-loop-b","kind":"publish"}')
[ "$(echo "$R" | jget "['isError']")" = "True" ] && echo "$R" | grep -q "FORBIDDEN_APP" && ok "get_logs 他人应用 FORBIDDEN_APP" || bad "get_logs 门禁" "$R"
R=$(mcp "$K1" get_logs '{"kind":"server"}')
[ "$(echo "$R" | jget "['isError']")" = "True" ] && echo "$R" | grep -q "FORBIDDEN" && ok "get_logs server 仅 admin（member 拒绝）" || bad "get_logs server 门禁" "$R"
R=$(mcp "$K1" get_logs '{"kind":"bogus"}')
[ "$(echo "$R" | jget "['isError']")" = "True" ] && echo "$R" | grep -q "VALIDATION" && ok "get_logs 非法 kind VALIDATION" || bad "get_logs kind" "$R"
curl -s "$BASE/api/health" | python3 -c "
import sys,json
d=json.load(sys.stdin)
assert d['status']=='ok', d
p=d['disk_usage_pct']
assert 0<=p<100, d
" && ok "health 含 disk_usage_pct 水位" || bad "health 水位" "$(curl -s "$BASE/api/health")"

# ---- 002 M2 数据管理（US1 浏览 + US2 单条删除；T004/T006）----
L=$(curl -s "$BASE/api/data/apps" -H "Authorization: Bearer $T1")
echo "$L" | python3 -c "
import sys,json
items=json.load(sys.stdin)['items']
assert [x['slug'] for x in items]==['e2e-loop-a'], items
assert items[0]['owner_name']=='e2edev1', items
" && ok "M2 apps：owner 仅本人应用" || bad "M2 apps owner" "$L"
L=$(curl -s "$BASE/api/data/apps" -H "Authorization: Bearer $TA")
echo "$L" | python3 -c "
import sys,json
assert len(json.load(sys.stdin)['items'])==2
" && ok "M2 apps：admin 全量" || bad "M2 apps admin" "$L"
L=$(curl -s "$BASE/api/data/e2e-loop-a/tables" -H "Authorization: Bearer $T1")
echo "$L" | python3 -c "
import sys,json
items=json.load(sys.stdin)['items']
assert items==[{'table':'todos','rows':1}], items
" && ok "M2 tables：todos 计数 1" || bad "M2 tables" "$L"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/data/e2e-loop-a/tables" -H "Authorization: Bearer $T2")
[ "$CODE" = "403" ] && ok "M2 他人应用 tables 403" || bad "M2 tables 越权" "$CODE"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/data/e2e-loop-a/tables")
[ "$CODE" = "401" ] && ok "M2 匿名 tables 401" || bad "M2 tables 匿名" "$CODE"
L=$(curl -s "$BASE/api/data/e2e-loop-a/tables/todos/schema" -H "Authorization: Bearer $T1")
echo "$L" | python3 -c "
import sys,json
names={c['name'] for c in json.load(sys.stdin)['columns']}
assert {'id','title','done','created_at'}<=names, names
" && ok "M2 schema：含自动列" || bad "M2 schema" "$L"
L=$(curl -s "$BASE/api/data/e2e-loop-a/tables/todos/records" -H "Authorization: Bearer $T1")
echo "$L" | python3 -c "
import sys,json
d=json.load(sys.stdin)
assert d['total']==1 and d['rows'][0]['title']=='a1', d
" && ok "M2 records：默认 id.desc + total" || bad "M2 records" "$L"
L=$(curl -s "$BASE/api/data/e2e-loop-a/tables/todos/records?filter_col=title&filter_op=like&filter_value=a" -H "Authorization: Bearer $T1")
[ "$(echo "$L" | jget "['total']")" = "1" ] && ok "M2 like 过滤命中" || bad "M2 like" "$L"
L=$(curl -s "$BASE/api/data/e2e-loop-a/tables/todos/records?filter_col=done&filter_op=eq&filter_value=true" -H "Authorization: Bearer $T1")
[ "$(echo "$L" | jget "['total']")" = "1" ] && ok "M2 bool eq 过滤命中" || bad "M2 eq bool" "$L"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/data/e2e-loop-a/tables/todos/records?limit=10" -H "Authorization: Bearer $T1")
[ "$CODE" = "400" ] && ok "M2 limit 非枚举 400" || bad "M2 limit" "$CODE"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/data/e2e-loop-a/tables/todos/records" -H "Authorization: Bearer $TA")
[ "$CODE" = "200" ] && ok "M2 admin 浏览他人应用 200" || bad "M2 admin records" "$CODE"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/data")
[ "$CODE" = "200" ] && ok "M2 SPA 回退 /data" || bad "M2 SPA /data" "$CODE"
R=$(mcp "$K1" insert_records '{"app":"e2e-loop-a","table":"todos","rows":[{"title":"a3-to-delete"}]}')
DID=$(echo "$R" | jget "['data']['inserted'][0]['id']")
[ -n "$DID" ] && ok "M2 预置：插入待删记录 id=$DID" || bad "M2 insert" "$R"
CODE=$(curl -s -o /dev/null -w '%{http_code}' -X DELETE "$BASE/api/data/e2e-loop-a/tables/todos/records/$DID" -H "Authorization: Bearer $T2")
[ "$CODE" = "403" ] && ok "M2 他人删除 403" || bad "M2 delete 越权" "$CODE"
CODE=$(curl -s -o "$DATA/del.json" -w '%{http_code}' -X DELETE "$BASE/api/data/e2e-loop-a/tables/todos/records/$DID" -H "Authorization: Bearer $T1")
[ "$CODE" = "200" ] && [ "$(jget "['affected']" < "$DATA/del.json")" = "1" ] && ok "M2 owner 单条删除 affected=1" || bad "M2 delete" "$CODE $(cat "$DATA/del.json")"
CODE=$(curl -s -o /dev/null -w '%{http_code}' -X DELETE "$BASE/api/data/e2e-loop-a/tables/todos/records/$DID" -H "Authorization: Bearer $T1")
[ "$CODE" = "404" ] && ok "M2 重复删除 404 记录不存在" || bad "M2 重复删除" "$CODE"
ROWS=$(curl -s "$BASE/rest/todos?id=eq.$DID&select=id" -H "Authorization: Bearer $DT_A" -H 'Accept-Profile: app_e2e-loop-a')
[ "$ROWS" = "[]" ] && ok "M2 删除后 /rest 该行消失（US2.5）" || bad "M2 rest 删除后" "$ROWS"
A=$(curl -s "$BASE/api/audit?action=data.delete&actor=e2edev1" -H "Authorization: Bearer $TA")
echo "$A" | python3 -c "
import sys,json
d=json.load(sys.stdin)
assert d['total']==2, d
res={r['result'] for r in d['items']}
assert res=={'ok','error'}, d
assert all(r['object_id']=='e2e-loop-a/todos' for r in d['items']), d
" && ok "M2 审计 data.delete：ok+not_found 各 1" || bad "M2 审计" "$A"
L=$(curl -s "$BASE/api/data/e2e-loop-a/tables" -H "Authorization: Bearer $T1")
[ "$(echo "$L" | jget "['items'][0]['rows']")" = "1" ] && ok "M2 删除后计数回 1" || bad "M2 删除后计数" "$L"

# ---- 优雅退出 ----
kill -TERM "$ADK_PID"
wait "$ADK_PID"; RC=$?
ADK_PID=""
[ "$RC" = "0" ] && ok "SIGTERM 优雅退出 exit 0" || bad "优雅退出" "exit $RC"

echo "=============================="
echo "[e2e] PASS=$PASS FAIL=$FAIL"
[ "$FAIL" = "0" ] || exit 1
echo "[e2e] 完整闭环通过（US4：两应用各自录数互不可见；US5：回滚秒级生效；US6：下架数据保留+审计可查；T028：日志可查+水位可见）"
