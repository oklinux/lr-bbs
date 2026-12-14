#!/bin/sh
# 一键构建并启动：后端 + 前端产物
set -e
cd "$(dirname "$0")"
go build -o bin/ofm ./cmd/ofm
if [ ! -d web/dist ]; then
  (cd web && npm install && npm run build)
fi
[ -f ofm.conf ] || cp ofm.conf.example ofm.conf
exec ./bin/ofm serve
