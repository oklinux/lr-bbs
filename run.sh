#!/bin/sh
# 一键构建并启动：后端 + 前端产物
set -e
cd "$(dirname "$0")"
go build -o bin/lr-bbs ./cmd/lr-bbs
if [ ! -d web/dist ]; then
  (cd web && npm install && npm run build)
fi
[ -f lr-bbs.conf ] || cp lr-bbs.conf.example lr-bbs.conf
exec ./bin/lr-bbs serve
