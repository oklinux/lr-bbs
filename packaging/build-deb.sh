#!/bin/sh
# 用 dpkg-deb 直接组包，不依赖 debhelper。
# 用法：packaging/build-deb.sh [版本号]   产物落在当前目录
set -e
cd "$(dirname "$0")/.."
VER=${1:-0.1.0}
ARCH=${ARCH:-$(dpkg --print-architecture)}

[ -d web/dist ] || { echo "先构建前端：cd web && npm run build" >&2; exit 1; }
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/lr-bbs ./cmd/lr-bbs

ROOT=$(mktemp -d)
chmod 755 "$ROOT"
trap 'rm -rf "$ROOT"' EXIT

install -Dm755 bin/lr-bbs                    "$ROOT/usr/sbin/lr-bbs"
mkdir -p "$ROOT/usr/share/lr-bbs"
cp -a web/dist                               "$ROOT/usr/share/lr-bbs/dist"
install -Dm644 packaging/lr-bbs.conf         "$ROOT/etc/lr-bbs/lr-bbs.conf"
install -Dm644 packaging/lr-bbs.service      "$ROOT/usr/lib/systemd/system/lr-bbs.service"
install -Dm644 packaging/lr-bbs.8            "$ROOT/usr/share/man/man8/lr-bbs.8"
install -Dm644 README.md                     "$ROOT/usr/share/doc/lr-bbs/README.md"
mkdir -p "$ROOT/var/lib/lr-bbs" "$ROOT/DEBIAN"
# 附件目录：家目录下的 data
install -d -m 0750 "$ROOT/home/lr-bbs/data"
install -d -m 0750 "$ROOT/var/backups/lr-bbs"

cat > "$ROOT/DEBIAN/control" <<CONTROL
Package: lr-bbs
Version: $VER
Architecture: $ARCH
Maintainer: oklinux <oklinux@users.noreply.github.com>
Installed-Size: $(du -sk "$ROOT" | cut -f1)
Section: web
Priority: optional
Depends: adduser, gzip
Homepage: https://github.com/oklinux/lr-bbs
Description: 论坛 / 博客 / Wiki 三合一站点
 Go 单二进制，SQLite 单文件库，前端 Vue 3 静态产物，
 静态文件、gzip、HTTPS 跳转都在进程里，不需要 nginx。
CONTROL

cat > "$ROOT/DEBIAN/postinst" <<'POSTINST'
#!/bin/sh
set -e
getent group lr-bbs >/dev/null || addgroup --system lr-bbs
getent passwd lr-bbs >/dev/null || adduser --system --ingroup lr-bbs \
  --home /home/lr-bbs --no-create-home --disabled-login --gecos lr-bbs lr-bbs
# 家目录指到附件所在位置，老安装也一并纠正
usermod -d /home/lr-bbs lr-bbs 2>/dev/null || true
mkdir -p /home/lr-bbs/data /var/backups/lr-bbs
# 备份包可能被 chattr +i 钉着，immutable 文件连 chown 都会被拒。
# 这里只保证目录归服务账号，包本身不去动它——它本来就是 lr-bbs 的。
chown lr-bbs:lr-bbs /var/lib/lr-bbs /home/lr-bbs /var/backups/lr-bbs 2>/dev/null || true
chown -Rf lr-bbs:lr-bbs /var/lib/lr-bbs 2>/dev/null || true
chown -Rf lr-bbs:lr-bbs /home/lr-bbs/data 2>/dev/null || true
chmod 750 /var/lib/lr-bbs /home/lr-bbs /home/lr-bbs/data /var/backups/lr-bbs
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload || true
  systemctl enable lr-bbs.service || true
  # 新装直接起；升级时 restart 让二进制换生效
  systemctl restart lr-bbs.service || true
fi
exit 0
POSTINST

cat > "$ROOT/DEBIAN/prerm" <<'PRERM'
#!/bin/sh
set -e
if [ -d /run/systemd/system ]; then
  systemctl stop lr-bbs.service || true
fi
exit 0
PRERM

cat > "$ROOT/DEBIAN/postrm" <<'POSTRM'
#!/bin/sh
set -e
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload || true
fi
if [ "$1" = "purge" ] && [ -d /run/systemd/system ]; then
  systemctl disable lr-bbs.service 2>/dev/null || true
fi
exit 0
POSTRM

chmod 755 "$ROOT/DEBIAN/postinst" "$ROOT/DEBIAN/prerm" "$ROOT/DEBIAN/postrm"
echo "/etc/lr-bbs/lr-bbs.conf" > "$ROOT/DEBIAN/conffiles"

mkdir -p dist
OUT="dist/lr-bbs_${VER}_${ARCH}.deb"
dpkg-deb --root-owner-group -Zxz --build "$ROOT" "$OUT" >/dev/null
echo "已生成 $OUT"
dpkg-deb -c "$OUT" | awk '{print $6}' | sed '/^$/d'
