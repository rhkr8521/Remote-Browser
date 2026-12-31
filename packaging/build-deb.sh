#!/bin/bash
# 사용법: packaging/build-deb.sh <버전> <계정/저장소> <출력 폴더>
set -euo pipefail
version=$1 repo=$2 out=$3
here=$(cd "$(dirname "$0")" && pwd)
image=${IMAGE:-ghcr.io/${repo,,}:$version}
maintainer=${MAINTAINER:-"${repo%%/*} <${repo%%/*}@users.noreply.github.com>"}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "버전 형식: 1.2.3" >&2; exit 1; }

keys() { grep -o '^[A-Z_]*=' "$here/files/$1"; }
diff <(keys config.env) <(keys config.en.env) || { echo "한국어와 영어 설정 파일의 항목이 다릅니다" >&2; exit 1; }

root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
chmod 755 "$root"
fill() { sed -e "s|@VERSION@|$version|g" -e "s|@REPO@|$repo|g" -e "s|@IMAGE@|$image|g" -e "s|@MAINTAINER@|$maintainer|g" "$1"; }
put() { install -d "$(dirname "$root/$3")"; fill "$here/$1" > "$root/$3"; chmod "$2" "$root/$3"; }

put files/remote-browser 755 usr/bin/remote-browser
put files/remote-browser.service 644 usr/lib/systemd/system/remote-browser.service
put files/config.env 644 usr/share/remote-browser/config.env
put files/config.en.env 644 usr/share/remote-browser/config.en.env
put files/logrotate 644 etc/logrotate.d/remote-browser
put debian/control 644 DEBIAN/control
for f in postinst prerm postrm; do put debian/$f 755 DEBIAN/$f; done
echo /etc/logrotate.d/remote-browser > "$root/DEBIAN/conffiles"

mkdir -p "$out"
dpkg-deb --root-owner-group -Zxz --build "$root" "$out/remote-browser_${version}_all.deb"
