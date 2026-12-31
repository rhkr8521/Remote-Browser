#!/bin/sh
# Claude 데스크톱 앱을 Anthropic 공식 저장소에서 받아 앱 사용자의 폴더에 둔다.
# apt가 서명을 확인하므로 변조된 파일은 설치되지 않는다. 관리자 권한 없이 실행한다.
set -eu
dir=$HOME/.local/lib/claude-desktop
t() { case "${LOG_LANG:-ko}" in ko*) echo "$1" ;; *) echo "$2" ;; esac; }
say() { echo "$(date +%H:%M:%S) $*"; }

current=$(cat "$dir/version" 2>/dev/null || true)
work=$(mktemp -d "$HOME/.claude-update.XXXXXX")
trap 'rm -rf "$work" "$dir.new"' EXIT
mkdir -p "$work/lists/partial" "$work/cache/archives/partial" "$(dirname "$dir")"
cat > "$work/apt.conf" <<C
Dir::Etc::sourcelist "/etc/remote-browser/claude.list";
Dir::Etc::sourceparts "/dev/null";
Dir::Etc::parts "/dev/null";
Dir::State::lists "$work/lists";
Dir::Cache "$work/cache";
Acquire::Languages "none";
Acquire::Retries "3";
C
export APT_CONFIG="$work/apt.conf"

# 이미 설치되어 있으면 업데이트를 확인하지 못해도 그대로 실행한다.
fail() { if [ -n "$current" ]; then say "$(t "Claude 업데이트를 확인하지 못해 설치된 버전으로 시작합니다." "Could not check for Claude updates, starting the installed version.")"; exit 0; fi; say "$1"; exit 1; }

[ -n "$current" ] || say "$(t "Claude를 Anthropic에서 내려받습니다 (약 200MB, 처음 한 번만)" "Downloading Claude from Anthropic (about 200 MB, first time only)")"
timeout 60 apt-get update -qq || fail "$(t "인터넷 연결을 확인하세요." "Check the internet connection.")"
latest=$(apt-cache show --no-all-versions claude-desktop | sed -n 's/^Version: //p')
[ -n "$latest" ] || fail "$(t "Claude 버전을 확인하지 못했습니다." "Could not find the Claude version.")"
if [ "$latest" = "$current" ]; then
  say "$(t "Claude $current (최신)" "Claude $current (up to date)")"
  exit 0
fi

cd "$work"
timeout 1800 apt-get download -qq claude-desktop || fail "$(t "내려받지 못했습니다." "The download failed.")"
rm -rf "$dir.new"
mkdir -p "$dir.new"
dpkg-deb --fsys-tarfile ./*.deb | tar -x --no-same-permissions -C "$dir.new" --strip-components=4 ./usr/lib/claude-desktop || fail "$(t "설치하지 못했습니다. 디스크 공간을 확인하세요." "Could not install. Check the disk space.")"
if ldd "$dir.new/claude-desktop" | grep 'not found'; then
  fail "$(t "Claude $latest 에 필요한 라이브러리가 이미지에 없습니다. remote-browser를 업데이트하세요." "The image lacks libraries that Claude $latest needs. Update remote-browser.")"
fi
echo "$latest" > "$dir.new/version"
rm -rf "$dir"
mv "$dir.new" "$dir"
say "$(t "Claude $latest 설치 완료" "Claude $latest installed")"
