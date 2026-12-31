#!/usr/bin/env bash
# AppDock E2E 完整闭环（T025 US4 + T026 US5 回滚 + T027 US6 下架/审计 + T028 日志/水位 + 002 M2 数据管理）。
# 用法：APPDOCK_TEST_DSN=postgres://appdock_admin@127.0.0.1:5434/postgres?sslmode=disable ./scripts/e2e.sh
# 依赖：Go、Node（模板 npm ci）、offline/pg17（测试库）、offline/postgrest、curl、python3。
# 流程：建号 → 双应用建表 → MCP 发布 A → 网页发布 B → SPA 托管 → MCP CRUD → 数据隔离 →
#       回滚闭环 → 下架/上架 + 审计 → get_logs/水位 → 优雅退出。断言失败即非零退出。
set -u
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DSN="${APPDOCK_TEST_DSN:?需设置 APPDOCK_TEST_DSN}"
PORT=$(python3 - <<'PY'
import socket
s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()
PY
)
PGRST_PORT=$(python3 - <<'PY'
import socket
s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()
PY
)
BASE="http://127.0.0.1:$PORT"
DATA=$(mktemp -d)
PGRST_PID=""; APP_PID=""
PASS=0; FAIL=0
ok()  { PASS=$((PASS+1)); echo "[e2e] PASS: $1"; }
bad() { FAIL=$((FAIL+1)); echo "[e2e] FAIL: $1 :: $2"; }
cleanup() {
  [ -n "$APP_PID" ] && kill -TERM "$APP_PID" 2>/dev/null
  [ -n "$PGRST_PID" ] && kill "$PGRST_PID" 2>/dev/null
  # 清场：删除本次应用 schema/role 与平台测试行（保留 admin 供下次）
  "$ROOT/offline/pg17/bin/psql" "$DSN" -v ON_ERROR_STOP=1 -q <<SQL >/dev/null 2>&1
DROP SCHEMA IF EXISTS "app_e2e-loop-a" CASCADE;
DROP SCHEMA IF EXISTS "app_e2e-loop-b" CASCADE;
DROP ROLE IF EXISTS "app_e2e-loop-a";
DROP ROLE IF EXISTS "app_e2e-loop-b";
TRUNCATE platform.api_keys, platform.publish_logs, platform.app_versions, platform.app_tables, platform.apps, platform.audit_logs RESTART IDENTITY CASCADE;
DELETE FROM platform.users WHERE username LIKE 'e2edev%';
SQL
  rm -rf "$DATA"
}
trap cleanup EXIT

jget() { python3 -c "import sys,json; d=json.load(sys.stdin); print(d$1)"; }

# MCP 调用：输出 JSON {isError, data|text}
mcp() { # $1=key $2=tool $3=argsJSON
  curl -s "$BASE/mcp" -H "Authorization: Bearer $1" -H 'Content-Type: application/json' \
    -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"$2\",\"arguments\":$3}}" \
  | python3 -c '
import sys,json
d=json.load(sys.stdin)
r=d.get("result",{})
out={"isError":r.get("isError",False)}
if "structuredContent" in r: out["data"]=r["structuredContent"]
else: out["text"]=(r.get("content") or [{}])[0].get("text","")
print(json.dumps(out,ensure_ascii=False))'
}

mkzip() { # $1=semver $2=name $3=out.zip [$4=index.html]
  local W="$DATA/w-$1"; mkdir -p "$W"
  cp -r "$ROOT/templates/app-template/." "$W/"
  rm -rf "$W/node_modules"
  python3 - "$W" "$1" "$2" <<'PY'
import json,sys
p=sys.argv[1]+"/appdock.json"
d=json.load(open(p)); d["version"]=sys.argv[2]; d["display_name"]=sys.argv[3]
json.dump(d,open(p,"w"),ensure_ascii=False)
PY
  if [ -n "${4:-}" ]; then cp "$4" "$W/index.html"; fi
  (cd "$W" && zip -qr "$3" .)
}

upload_put() { # $1=token $2=uploadUrl $3=zip -> http code
  curl -s -o "$DATA/put.json" -w '%{http_code}' -X PUT "$BASE$2" \
    -H "Authorization: Bearer $1" -F "file=@$3" -F "changelog=e2e"
}

echo "[e2e] build"
cd "$ROOT"
export PATH="$HOME/sdk/go/bin:$PATH"
go build -o bin/appdock ./cmd/appdock || { echo "build fail"; exit 1; }

# PostgREST（JWT 密钥与平台一致）
SECRET="e2e-secret-0123456789abcdef0123456789abcdef"
ENC_DSN=$(python3 -c "import urllib.parse,sys; print(urllib.parse.quote(sys.argv[1],safe=''))" "$DSN")
cat > "$DATA/pgrst.conf" <<EOF
db-uri = "$ENC_DSN"
db-schemas = "public"
db-anon-role = "appdock_admin"
jwt-secret = "$SECRET"
server-port = $PGRST_PORT
server-host = "127.0.0.1"
EOF
"$ROOT/offline/postgrest" "$DATA/pgrst.conf" > "$DATA/pgrst.log" 2>&1 &
PGRST_PID=$!

APPDOCK_LISTEN="127.0.0.1:$PORT" APPDOCK_DATA_DIR="$DATA/appdata" \
APPDOCK_JWT_SECRET="$SECRET" APPDOCK_DATABASE_URL="$DSN" \
APPDOCK_POSTGREST_URL="http://127.0.0.1:$PGRST_PORT" \
APPDOCK_PUBLIC_URL="$BASE" APPDOCK_INITIAL_ADMIN_PASSWORD="e2e-initial-pw-1" \
  "$ROOT/bin/appdock" > "$DATA/app.log" 2>&1 &
APP_PID=$!
for i in $(seq 1 50); do curl -sf "$BASE/healthz" >/dev/null 2>&1 && break; sleep 0.2; done
curl -sf "$BASE/healthz" >/dev/null || { echo "server not up"; cat "$DATA/app.log"; exit 1; }
for i in $(seq 1 50); do curl -sf "http://127.0.0.1:$PGRST_PORT/" >/dev/null 2>&1 && break; sleep 0.2; done

# ---- 建号（admin 首登改密 + 两开发者）----
login() { curl -s -X POST "$BASE/api/auth/login" -H 'Content-Type: application/json' -d "{\"username\":\"$1\",\"password\":\"$2\"}"; }
TA=$(login admin e2e-initial-pw-1 | jget "['token']")
curl -s -X POST "$BASE/api/auth/change-password" -H "Authorization: Bearer $TA" -H 'Content-Type: application/json' \
  -d '{"old_password":"e2e-initial-pw-1","new_password":"e2e-admin-pw-2"}' >/dev/null
TA=$(login admin e2e-admin-pw-2 | jget "['token']")
curl -s -X POST "$BASE/api/admin/users" -H "Authorization: Bearer $TA" -H 'Content-Type: application/json' -d '{"username":"e2edev1"}' > "$DATA/u1.json"
curl -s -X POST "$BASE/api/admin/users" -H "Authorization: Bearer $TA" -H 'Content-Type: application/json' -d '{"username":"e2edev2"}' > "$DATA/u2.json"
P1=$(jget "['initial_password']" < "$DATA/u1.json"); P2=$(jget "['initial_password']" < "$DATA/u2.json")
T1=$(login e2edev1 "$P1" | jget "['token']"); T2=$(login e2edev2 "$P2" | jget "['token']")
curl -s -X POST "$BASE/api/auth/change-password" -H "Authorization: Bearer $T1" -H 'Content-Type: application/json' -d "{\"old_password\":\"$P1\",\"new_password\":\"e2edev1-pw-2\"}" >/dev/null
curl -s -X POST "$BASE/api/auth/change-password" -H "Authorization: Bearer $T2" -H 'Content-Type: application/json' -d "{\"old_password\":\"$P2\",\"new_password\":\"e2edev2-pw-2\"}" >/dev/null
T1=$(login e2edev1 e2edev1-pw-2 | jget "['token']"); T2=$(login e2edev2 e2edev2-pw-2 | jget "['token']")
K1=$(curl -s -X POST "$BASE/api/keys" -H "Authorization: Bearer $T1" -H 'Content-Type: application/json' -d '{"name":"k1"}' | jget "['key']")
K2=$(curl -s -X POST "$BASE/api/keys" -H "Authorization: Bearer $T2" -H 'Content-Type: application/json' -d '{"name":"k2"}' | jget "['key']")
[ -n "$TA" ] && [ -n "$K1" ] && [ -n "$K2" ] && ok "账号/Key 就绪" || bad "账号" "tokens missing"

# ---- US1/US2：两应用建表（MCP）----
R=$(mcp "$K1" create_app '{"slug":"e2e-loop-a","display_name":"E2E应用A"}')
[ "$(echo "$R" | jget "['isError']")" = "False" ] && ok "create_app A" || bad "create_app A" "$R"
R=$(mcp "$K2" create_app '{"slug":"e2e-loop-b","display_name":"E2E应用B"}')
[ "$(echo "$R" | jget "['isError']")" = "False" ] && ok "create_app B" || bad "create_app B" "$R"
R=$(mcp "$K1" create_table '{"app":"e2e-loop-a","table":"todos","columns":[{"name":"title","type":"text"},{"name":"done","type":"bool","default":"false"}]}')
[ "$(echo "$R" | jget "['isError']")" = "False" ] && ok "create_table A.todos" || bad "create_table A" "$R"
R=$(mcp "$K2" create_table '{"app":"e2e-loop-b","table":"todos","columns":[{"name":"title","type":"text"}]}')
[ "$(echo "$R" | jget "['isError']")" = "False" ] && ok "create_table B.todos" || bad "create_table B" "$R"

# ---- US3：MCP 发布 A v1（模板构建）----
mkzip 1.0.0 "E2E应用A" "$DATA/a-v1.zip"
R=$(mcp "$K1" get_upload_url '{"app":"e2e-loop-a","version":"1.0.0"}')
UP=$(echo "$R" | jget "['data']['upload_url']")
CODE=$(upload_put "$T1" "$UP" "$DATA/a-v1.zip")
[ "$CODE" = "200" ] && ok "MCP 通道发布 A v1" || bad "MCP 发布" "$CODE $(cat "$DATA/put.json")"
R=$(mcp "$K1" publish_status '{"app":"e2e-loop-a","version":"1.0.0"}')
[ "$(echo "$R" | jget "['data']['status']")" = "published" ] && ok "publish_status=published" || bad "publish_status" "$R"

# ---- US4：门户列表双应用 + /rest 数据隔离 ----
L=$(curl -s "$BASE/api/apps" -H "Authorization: Bearer $TA")
echo "$L" | python3 -c "
import sys,json
apps=json.load(sys.stdin)['apps']
slugs={a['slug'] for a in apps}
assert {'e2e-loop-a','e2e-loop-b'}<=slugs, slugs
assert all(a['url'].startswith('http') for a in apps)
" && ok "门户列表：双应用可点开（url 含 origin）" || bad "门户列表" "$L"
L=$(curl -s "$BASE/api/apps?mine=1" -H "Authorization: Bearer $T1")
[ "$(echo "$L" | jget "['apps'][0]['slug']")" = "e2e-loop-a" ] && ok "mine=1 仅本人应用" || bad "mine" "$L"

DT_A=$(curl -s -X POST "$BASE/api/apps/e2e-loop-a/token" -H "Authorization: Bearer $T1" | jget "['token']")
DT_B=$(curl -s -X POST "$BASE/api/apps/e2e-loop-b/token" -H "Authorization: Bearer $T2" | jget "['token']")
CODE=$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/rest/todos" -H "Authorization: Bearer $DT_A" \
  -H 'Content-Type: application/json' -H 'Content-Profile: app_e2e-loop-a' -H 'Prefer: return=representation' -d '{"title":"a1"}')
[ "$CODE" = "201" ] && ok "/rest 写 A.todos（Accept-Profile 头路由）" || bad "/rest 写" "$CODE"
ROWS=$(curl -s "$BASE/rest/todos?select=title" -H "Authorization: Bearer $DT_A" -H 'Accept-Profile: app_e2e-loop-a')
[ "$ROWS" = '[{"title":"a1"}]' ] && ok "/rest 读 A 数据" || bad "/rest 读" "$ROWS"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/rest/todos?select=title" -H "Authorization: Bearer $DT_B" -H 'Accept-Profile: app_e2e-loop-a')
[ "$CODE" = "403" ] || [ "$CODE" = "401" ] && ok "跨应用读被拒（$CODE）" || bad "隔离" "$CODE"

# ---- MCP CRUD（US4 数据通道）----
R=$(mcp "$K1" insert_records '{"app":"e2e-loop-a","table":"todos","rows":[{"title":"a1"},{"title":"a2"}]}')
[ "$(echo "$R" | jget "['data']['inserted']")" = "2" ] && ok "MCP insert 2 行" || bad "MCP insert" "$R"
R=$(mcp "$K1" query_records '{"app":"e2e-loop-a","table":"todos","filter":{"col":"title","op":"eq","value":"a1"}}')
A1ID=$(echo "$R" | jget "['data']['rows'][0]['id']")
[ -n "$A1ID" ] && ok "MCP query filter 命中" || bad "MCP query" "$R"
R=$(mcp "$K1" update_records "{\"app\":\"e2e-loop-a\",\"table\":\"todos\",\"filter\":{\"col\":\"id\",\"op\":\"eq\",\"value\":\"$A1ID\"},\"values\":{\"done\":true}}")
[ "$(echo "$R" | jget "['data']['affected']")" = "1" ] && ok "MCP update affected=1" || bad "MCP update" "$R"
R=$(mcp "$K1" query_records '{"app":"e2e-loop-a","table":"todos","filter":{"col":"title","op":"eq","value":"a2"}}')
A2ID=$(echo "$R" | jget "['data']['rows'][0]['id']")
R=$(mcp "$K1" delete_records "{\"app\":\"e2e-loop-a\",\"table\":\"todos\",\"filter\":{\"col\":\"id\",\"op\":\"eq\",\"value\":\"$A2ID\"}}")
[ "$(echo "$R" | jget "['data']['affected']")" = "1" ] && ok "MCP delete affected=1" || bad "MCP delete" "$R"
R=$(mcp "$K2" query_records '{"app":"e2e-loop-a","table":"todos"}')
echo "$R" | grep -q FORBIDDEN_APP && ok "MCP 跨应用数据拒绝" || bad "MCP 隔离" "$R"

# ---- US3：网页发布 B v1 + SPA/bundle ----
mkzip 1.0.0 "E2E应用B" "$DATA/b-v1.zip"
curl -s -X POST "$BASE/api/apps" -H "Authorization: Bearer $T2" -H 'Content-Type: application/json' -d '{"slug":"e2e-loop-b","display_name":"E2E应用B"}' >/dev/null
U=$(curl -s -X POST "$BASE/api/apps/e2e-loop-b/versions" -H "Authorization: Bearer $T2" -H 'Content-Type: application/json' -d '{"semver":"1.0.0"}' | jget "['upload_url']")
CODE=$(upload_put "$T2" "$U" "$DATA/b-v1.zip")
[ "$CODE" = "200" ] && ok "网页通道发布 B v1" || bad "网页发布" "$CODE $(cat "$DATA/put.json")"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/apps/e2e-loop-b/")
[ "$CODE" = "200" ] && ok "B SPA 入口 200" || bad "B SPA" "$CODE"
ASSET=$(curl -s "$BASE/apps/e2e-loop-b/" | grep -o '/apps/e2e-loop-b/assets/index-[^"]*\.js' | head -1)
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE$ASSET")
[ "$CODE" = "200" ] && ok "B bundle 绝对路径可达" || bad "B bundle" "$CODE $ASSET"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/apps/e2e-loop-b/deep/link")
[ "$CODE" = "200" ] && ok "B SPA fallback" || bad "B fallback" "$CODE"
for P in / /login /keys /publish /versions /audit /users; do
  CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE$P")
  [ "$CODE" = "200" ] || bad "portal SPA $P" "$CODE"
done
ok "门户 SPA 全路由回退"

# ---- US5：A v2 → 回滚 v1 → 再发 v3（MCP 与网页双通道闭环）----
printf '<!doctype html><html><body>A-V2-MARKER</body></html>' > "$DATA/v2.html"
mkzip 2.0.0 "E2E应用A" "$DATA/a-v2.zip" "$DATA/v2.html"
R=$(mcp "$K1" get_upload_url '{"app":"e2e-loop-a","version":"2.0.0"}')
UP=$(echo "$R" | jget "['data']['upload_url']")
CODE=$(upload_put "$T1" "$UP" "$DATA/a-v2.zip")
[ "$CODE" = "200" ] && ok "A v2 发布（MCP）" || bad "A v2" "$CODE"
curl -s "$BASE/apps/e2e-loop-a/" | grep -q "A-V2-MARKER" && ok "v2 内容生效" || bad "v2 内容" "marker missing"
U=$(curl -s -X POST "$BASE/api/apps/e2e-loop-a/versions/1.0.0/rollback" -H "Authorization: Bearer $T1" -H 'Content-Type: application/json' -d '{}')
curl -s "$BASE/apps/e2e-loop-a/" | grep -q "A-V2-MARKER" && bad "回滚内容" "still v2" || ok "回滚后 v2 标记消失"
H=$(curl -s "$BASE/api/apps/e2e-loop-a/versions" -H "Authorization: Bearer $T1")
echo "$H" | python3 -c "
import sys,json
vs=json.load(sys.stdin)['versions']
cur=[v for v in vs if v['is_current']]
assert len(cur)==1 and cur[0]['semver']=='1.0.0', cur
assert all(v['semver']!='1.0.0' or v['bundle_path'] for v in vs)
" && ok "回滚 current=v1.0.0 且 bundle 保留" || bad "回滚历史" "$H"
printf '<!doctype html><html><body>A-V3-MARKER</body></html>' > "$DATA/v3.html"
mkzip 3.0.0 "E2E应用A" "$DATA/a-v3.zip" "$DATA/v3.html"
U=$(curl -s -X POST "$BASE/api/apps/e2e-loop-a/versions" -H "Authorization: Bearer $T1" -H 'Content-Type: application/json' -d '{"semver":"3.0.0"}' | jget "['upload_url']")
CODE=$(upload_put "$T1" "$U" "$DATA/a-v3.zip")
[ "$CODE" = "200" ] && curl -s "$BASE/apps/e2e-loop-a/" | grep -q "A-V3-MARKER" && ok "回滚后再发 v3 成功（AC5.4）" || bad "v3" "$CODE"
curl -s -X POST "$BASE/api/apps/e2e-loop-a/versions/2.0.0/rollback" -H "Authorization: Bearer $T1" -H 'Content-Type: application/json' -d '{}' >/dev/null
H=$(curl -s "$BASE/api/apps/e2e-loop-a/versions" -H "Authorization: Bearer $T1")
echo "$H" | python3 -c "
import sys,json
cur=[v for v in json.load(sys.stdin)['versions'] if v['is_current']]
assert cur[0]['semver']=='2.0.0'
" && ok "再回滚 v2（历史不丢失）" || bad "再回滚" "$H"

# ---- US6：下架 → 列表隐藏/入口 404/数据保留 → 上架恢复 + 审计 ----
curl -s -X POST "$BASE/api/apps/e2e-loop-a/unpublish" -H "Authorization: Bearer $T1" >/dev/null
L=$(curl -s "$BASE/api/apps" -H "Authorization: Bearer $T2")
echo "$L" | grep -q "e2e-loop-a" && bad "下架列表" "still visible" || ok "下架后他人列表隐藏"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/apps/e2e-loop-a/")
[ "$CODE" = "404" ] && ok "下架入口 404" || bad "下架入口" "$CODE"
ROWS=$(curl -s "$BASE/rest/todos?select=title&title=eq.a1" -H "Authorization: Bearer $DT_A" -H 'Accept-Profile: app_e2e-loop-a')
[ "$ROWS" = '[{"title":"a1"}]' ] && ok "下架数据保留可读（AC6.3）" || bad "下架数据" "$ROWS"
CODE=$(curl -s -o /dev/null -w '%{http_code}' -X POST "$BASE/api/apps/e2e-loop-a/token" -H "Authorization: Bearer $T2")
[ "$CODE" = "404" ] && ok "下架非 owner 换 token 404（存在性隐藏）" || bad "下架 token" "$CODE"
curl -s -X POST "$BASE/api/apps/e2e-loop-a/publish" -H "Authorization: Bearer $T1" >/dev/null
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/apps/e2e-loop-a/")
[ "$CODE" = "200" ] && ok "上架恢复" || bad "上架" "$CODE"
A=$(curl -s "$BASE/api/audit?action=app.unpublish&actor=e2edev1" -H "Authorization: Bearer $TA")
echo "$A" | python3 -c "
import sys,json
d=json.load(sys.stdin)
assert d['total']==1, d
r=d['items'][0]
assert r['actor_name']=='e2edev1' and r['object_id']=='e2e-loop-a', r
" && ok "admin 审计 action+actor 过滤：下架记录恰 1 条且操作人已解析" || bad "审计" "$A"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/audit?page=0" -H "Authorization: Bearer $TA")
[ "$CODE" = "400" ] && ok "审计 page=0 返回 400" || bad "审计分页" "$CODE"

# ---- T028：get_logs + health 水位 ----
R=$(mcp "$K1" get_logs '{"app":"e2e-loop-a","kind":"publish","limit":50}')
echo "$R" | python3 -c "
import sys,json
d=json.load(sys.stdin)
assert not d['isError'], d
logs=d['data']['logs']
assert any(l['action']=='publish' and l['semver']=='1.0.0' for l in logs), logs
assert any(l['action']=='rollback' for l in logs), logs
assert all({'ts','actor_name','action','semver','result','message'}<=set(l) for l in logs), logs
" && ok "get_logs publish：A 发布+回滚日志可查且结构符合契约" || bad "get_logs publish" "$R"
R=$(mcp "$K2" get_logs '{"app":"e2e-loop-a","kind":"publish"}')
echo "$R" | grep -q FORBIDDEN_APP && ok "get_logs 他人应用 FORBIDDEN_APP" || bad "get_logs 隔离" "$R"
R=$(mcp "$K1" get_logs '{"kind":"server"}')
echo "$R" | grep -q FORBIDDEN_APP && ok "get_logs server 仅 admin（member 拒绝）" || bad "get_logs server 权限" "$R"
R=$(mcp "$K1" get_logs '{"app":"e2e-loop-a","kind":"bogus"}')
echo "$R" | grep -q VALIDATION && ok "get_logs 非法 kind VALIDATION" || bad "get_logs kind" "$R"
HZ=$(curl -s "$BASE/healthz")
echo "$HZ" | python3 -c "
import sys,json
d=json.load(sys.stdin)
assert isinstance(d['disk_usage_pct'],(int,float)) and 0<=d['disk_usage_pct']<=100, d
" && ok "health 含 disk_usage_pct 水位" || bad "health 水位" "$HZ"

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
kill -TERM "$APP_PID"
wait "$APP_PID" 2>/dev/null
RC=$?
APP_PID=""
[ "$RC" = "0" ] && ok "SIGTERM 优雅退出 exit 0" || bad "优雅退出" "rc=$RC"

echo "=============================="
echo "[e2e] PASS=$PASS FAIL=$FAIL"
if [ "$FAIL" = "0" ]; then
  echo "[e2e] 完整闭环通过（US4：两应用各自录数互不可见；US5：回滚秒级生效；US6：下架数据保留+审计可查；T028：日志可查+水位可见）"
else
  echo "[e2e] 存在失败断言"; exit 1
fi
