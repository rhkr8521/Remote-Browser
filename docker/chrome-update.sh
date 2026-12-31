#!/bin/sh
# Chrome을 Google 공식 저장소에서 받아 /data/chrome 에 둔다.
# apt가 Google의 서명을 확인하므로 변조된 파일은 설치되지 않는다.
set -eu
dir=$DATA_DIR/chrome
export APT_CONFIG=/etc/remote-browser/chrome-apt.conf
t() { case "${LOG_LANG:-ko}" in ko*) echo "$1" ;; *) echo "$2" ;; esac; }
say() { echo "$(date +%H:%M:%S) $*"; }

current=$(cat "$dir/version" 2>/dev/null || true)
work=$(mktemp -d)
trap 'rm -rf "$work" "$dir.new"' EXIT
chmod 755 "$work"
mkdir -p /tmp/chrome-apt/lists/partial /tmp/chrome-apt/cache/archives/partial

[ -n "$current" ] || say "$(t "Chrome을 Google에서 내려받습니다 (약 140MB, 처음 한 번만)" "Downloading Chrome from Google (about 140 MB, first time only)")"
timeout 60 apt-get update -qq
latest=$(apt-cache show --no-all-versions google-chrome-stable | sed -n 's/^Version: //p')
[ -n "$latest" ]
if [ "$latest" = "$current" ]; then
  say "$(t "Chrome $current (최신)" "Chrome $current (up to date)")"
  exit 0
fi

cd "$work"
timeout 1200 apt-get download -qq google-chrome-stable
rm -rf "$dir.new"
mkdir -p "$dir.new"
dpkg-deb --fsys-tarfile ./*.deb | tar -x -C "$dir.new" --strip-components=4 ./opt/google/chrome
if ldd "$dir.new/chrome" | grep 'not found'; then
  say "$(t "Chrome $latest 에 필요한 라이브러리가 이미지에 없습니다. remote-browser를 업데이트하세요." "The image lacks libraries that Chrome $latest needs. Update remote-browser.")"
  exit 1
fi
echo "$latest" > "$dir.new/version"
rm -rf "$dir"
mv "$dir.new" "$dir"
say "$(t "Chrome $latest 설치 완료" "Chrome $latest installed")"
