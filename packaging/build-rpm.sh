#!/bin/sh
# 需要 rpmbuild。先在 web/ 里 npm run build 出 dist。
# 用法：packaging/build-rpm.sh [版本号]
set -e
cd "$(dirname "$0")/.."
VER=${1:-0.1.0}
command -v rpmbuild >/dev/null || { echo "没装 rpmbuild（dnf install rpm-build）" >&2; exit 1; }
[ -d web/dist ] || { echo "先构建前端：cd web && npm run build" >&2; exit 1; }

TOP=$(mktemp -d)
trap 'rm -rf "$TOP"' EXIT
mkdir -p "$TOP"/{BUILD,RPMS,SOURCES,SPECS,SRPMS}
tar czf "$TOP/SOURCES/lr-bbs-$VER.tar.gz" \
    --exclude=web/node_modules --exclude=dist --exclude=.git --exclude=bin \
    --transform "s,^\.,lr-bbs-$VER," .
cp packaging/lr-bbs.service packaging/lr-bbs.conf packaging/lr-bbs.8 "$TOP/SOURCES/"
sed "s/^Version:.*/Version:        $VER/" packaging/lr-bbs.spec > "$TOP/SPECS/lr-bbs.spec"

mkdir -p dist
rpmbuild --define "_topdir $TOP" -ba "$TOP/SPECS/lr-bbs.spec"
find "$TOP/RPMS" -name '*.rpm' -exec cp {} dist/ \;
ls -lh dist/*.rpm
