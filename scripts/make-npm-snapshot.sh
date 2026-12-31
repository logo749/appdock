#!/usr/bin/env bash
# 生成前端 npm 依赖快照（T029，偏差②落实）：lockfile + node_modules 打包，
# 供完全离线的开发机解压后直接 `npm run build`（无需 npm install/网络）。
# 产物：offline/npm-snapshot.tar.gz + offline/npm-snapshot.sha256（均不入库）。
set -euo pipefail
cd "$(dirname "$0")/.."

for d in web/portal template/app; do
  [ -f "${d}/package-lock.json" ] || { echo "FAIL: ${d}/package-lock.json 缺失（先在有网开发机 npm install）"; exit 1; }
  [ -d "${d}/node_modules" ] || { echo "FAIL: ${d}/node_modules 缺失（先 npm ci）"; exit 1; }
done

tar czf offline/npm-snapshot.tar.gz \
  --exclude='node_modules/.vite' \
  web/portal/package-lock.json web/portal/node_modules \
  template/app/package-lock.json template/app/node_modules

sha256sum offline/npm-snapshot.tar.gz > offline/npm-snapshot.sha256
echo "OK: offline/npm-snapshot.tar.gz"
cat offline/npm-snapshot.sha256
echo "离线开发机用法：仓库根 tar xzf offline/npm-snapshot.tar.gz 后直接 npm run build / npm run check"
