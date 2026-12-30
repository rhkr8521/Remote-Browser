#!/bin/sh
# Claude 데스크톱 앱을 Anthropic 공식 저장소에서 받아 앱 사용자의 폴더에 둔다.
# apt가 서명을 확인하므로 변조된 파일은 설치되지 않는다. 관리자 권한 없이 실행한다.
set -eu
dir=$HOME/.local/lib/claude-desktop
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
fail() { if [ -n "$current" ]; then say "Claude 업데이트를 확인하지 못해 설치된 버전으로 시작합니다."; exit 0; fi; say "$1"; exit 1; }

[ -n "$current" ] || say "Claude를 Anthropic에서 내려받습니다 (약 200MB, 처음 한 번만)"
timeout 60 apt-get update -qq || fail "인터넷 연결을 확인하세요."
latest=$(apt-cache show --no-all-versions claude-desktop | sed -n 's/^Version: //p')
[ -n "$latest" ] || fail "Claude 버전을 확인하지 못했습니다."
if [ "$latest" = "$current" ]; then
  say "Claude $current (최신)"
  exit 0
fi

cd "$work"
timeout 1800 apt-get download -qq claude-desktop || fail "내려받지 못했습니다."
rm -rf "$dir.new"
mkdir -p "$dir.new"
dpkg-deb --fsys-tarfile ./*.deb | tar -x --no-same-permissions -C "$dir.new" --strip-components=4 ./usr/lib/claude-desktop || fail "설치하지 못했습니다. 디스크 공간을 확인하세요."
if ldd "$dir.new/claude-desktop" | grep 'not found'; then
  fail "Claude $latest 에 필요한 라이브러리가 이미지에 없습니다. remote-browser를 업데이트하세요."
fi
echo "$latest" > "$dir.new/version"
rm -rf "$dir"
mv "$dir.new" "$dir"
say "Claude $latest 설치 완료"
