#!/bin/sh
# Windows용 카카오톡을 Wine으로 실행한다: kakaotalk update | run | show | folder <폴더>
# Wine은 Debian 공식 저장소에서(apt가 서명 확인), 카카오톡은 카카오 공식 서버에서 받아
# 카카오의 전자 서명을 확인한 뒤 설치한다. 관리자 권한 없이 전용 사용자의 폴더에만 둔다.
set -eu
t() { case "${LOG_LANG:-ko}" in ko*) echo "$1" ;; *) echo "$2" ;; esac; }
say() { echo "$(date +%H:%M:%S) $*"; }
url=https://app-pc.kakaocdn.net/talk/win32/x64/KakaoTalk_Setup.exe
dir=$HOME/.local/lib/wine # 이미지의 /usr/lib/wine 등이 이곳을 가리킨다
export WINEPREFIX="$HOME/.wine" WINEARCH=win64 WINEDEBUG=-all
export WINEDLLOVERRIDES="mscoree,mshtml=;winemenubuilder.exe=d" LD_LIBRARY_PATH="$dir/usr/lib/x86_64-linux-gnu"
wine=/usr/lib/wine/wine64 server=/usr/lib/wine/wineserver64
look=1 # 글꼴이나 화면 설정을 바꾸면 올린다. 이미 설치한 곳에도 다시 적용된다
exe="$WINEPREFIX/drive_c/Program Files/Kakao/KakaoTalk/KakaoTalk.exe"
# 카카오톡은 처음 켤 때 시스템 언어를 따른다.
case "${LANGUAGE:-ko}" in ko*) export LANG=ko_KR.UTF-8 LC_ALL=ko_KR.UTF-8 ;; *) export LANG=C.UTF-8 LC_ALL=C.UTF-8 ;; esac

kill_wine() { [ ! -x "$server" ] || timeout 5 "$server" -k 2>/dev/null || true; }
alive() { pgrep -u "$(id -u)" -f 'KakaoTalk[^/\\]*\.exe' >/dev/null; }

get_wine() {
  mkdir -p "$work/lists/partial" "$work/cache/archives/partial" "$work/new"
  cat > "$work/apt.conf" <<C
APT::Architectures { "amd64"; "i386"; };
Dir::Etc::parts "/dev/null";
Dir::State::lists "$work/lists";
Dir::Cache "$work/cache";
Acquire::Languages "none";
Acquire::Retries "3";
C
  export APT_CONFIG="$work/apt.conf"
  timeout 120 apt-get update -qq || return 1
  latest=$(apt-cache show --no-all-versions wine64 | sed -n 's/^Version: //p')
  [ -n "$latest" ] || return 1
  if [ "$latest" = "$(cat "$dir/version" 2>/dev/null)" ]; then touch "$dir/version"; return 0; fi
  say "$(t "Wine $latest 을(를) Debian에서 내려받습니다 (약 220MB)" "Downloading Wine $latest from Debian (about 220 MB)")"
  # 설치 프로그램이 32비트라 32비트용 Windows 파일도 필요하다.
  # shellcheck disable=SC2046
  (cd "$work" && timeout 1800 apt-get download -qq $(apt-get install -s --no-install-recommends wine64 | awk '/^Inst/{print $2}') libwine:i386) || return 1
  for deb in "$work"/*.deb; do
    case "$deb" in
      */libwine_*_i386.deb) dpkg-deb --fsys-tarfile "$deb" | tar -x --no-same-permissions -C "$work/new" ./usr/lib/i386-linux-gnu/wine/i386-windows ;;
      *) dpkg-deb --fsys-tarfile "$deb" | tar -x --no-same-permissions -C "$work/new" --exclude=./usr/share/doc --exclude=./usr/share/man ;;
    esac || return 1
  done
  mv "$work/new/usr/lib/i386-linux-gnu/wine/i386-windows" "$work/new/usr/lib/x86_64-linux-gnu/wine/" || return 1
  python3 -I /usr/local/lib/remote-browser/wine-slim.py "$work/new" || return 1
  python3 -I /usr/local/lib/remote-browser/wine-emoji.py "$work/new" || true
  echo "$latest" > "$work/new/version"
  rm -rf "$dir"
  mkdir -p "$(dirname "$dir")"
  mv "$work/new" "$dir"
}

# 서명이 맞는지뿐 아니라 서명한 곳이 카카오인지도 확인한다.
signed_by_kakao() {
  osslsigncode verify -ignore-crl -CAfile /etc/ssl/certs/ca-certificates.crt -in "$1" > "$work/signature" 2>&1 || return 1
  awk '/^Signing certificate chain verified using/{chain=1} chain&&/Signer #0:/{leaf=1;next} leaf&&/Subject:/{print;exit}' "$work/signature" | grep -q '/O=Kakao Corp\./'
}

get_kakaotalk() {
  # 이미 설치돼 있으면 오래 기다리지 않고 있는 것을 쓴다. 처음이면 잠깐의 끊김은 다시 시도한다.
  tries=4; [ -e "$HOME/.kakaotalk-version" ] && tries=0
  head=$(curl -fsSI -m 20 --retry "$tries" --retry-connrefused "$url" | tr -d '\r' | sed -n 's/^\(Last-Modified\|Content-Length\): //Ip') && [ -n "$head" ] || return 1
  [ ! -f "$exe" ] || [ "$head" != "$(cat "$HOME/.kakaotalk-version" 2>/dev/null)" ] || return 0
  say "$(t "카카오톡을 카카오에서 내려받습니다 (약 90MB)" "Downloading KakaoTalk from Kakao (about 90 MB)")"
  curl -fsS --proto '=https' --retry 3 --max-time 1800 -o "$work/setup.exe" "$url" || return 1
  if ! signed_by_kakao "$work/setup.exe"; then
    say "$(t "내려받은 파일이 카카오가 서명한 것이 아니어서 설치하지 않습니다." "The downloaded file is not signed by Kakao, so it was not installed.")"
    return 1
  fi
  if [ ! -f "$WINEPREFIX/system.reg" ]; then timeout 120 "$wine" wineboot -i || return 1; fi
  timeout 300 "$wine" "$work/setup.exe" /S || return 1
  kill_wine
  [ -f "$exe" ] || return 1
  echo "$head" > "$HOME/.kakaotalk-version"
  say "$(t "카카오톡 설치 완료" "KakaoTalk installed")"
}

# 이모지가 든 글꼴을 쓰게 하고, 전송하면 번지는 색 번짐 처리(ClearType)를 끈다.
set_look() {
  [ "$look" != "$(cat "$HOME/.kakaotalk-look" 2>/dev/null)" ] || return 0
  python3 -I /usr/local/lib/remote-browser/wine-emoji.py "$dir" || true
  mkdir -p "$HOME/.local/share/fonts"
  ln -sfn /usr/lib/remote-browser/fonts "$HOME/.local/share/fonts/remote-browser"
  timeout 60 "$wine" regedit /S 'Z:\etc\remote-browser\kakao.reg' || return 1
  timeout 20 "$server" -k || true # 설정을 저장하고 끝낸다
  echo "$look" > "$HOME/.kakaotalk-look"
}

update() {
  unset DISPLAY # 설치하는 동안의 창이 사용자에게 보이지 않게 한다
  kill_wine     # 비정상으로 끝나 남아 있을 수 있다
  work=$(mktemp -d "$HOME/.update.XXXXXX")
  trap 'rm -rf "$work"' EXIT
  if [ ! -f "$exe" ] && [ "$(df -Pk "$HOME" | awk 'NR==2{print $4}')" -lt 2000000 ]; then
    say "$(t "디스크 공간이 부족합니다. 2GB 이상 비워 주세요." "Not enough disk space. Free at least 2 GB.")"
    exit 1
  fi
  # Wine은 일주일에 한 번만 확인한다.
  if [ -z "$(find "$dir/version" -mtime -7 2>/dev/null)" ] && ! get_wine; then
    if [ ! -f "$dir/version" ]; then say "$(t "Wine을 내려받지 못했습니다. 인터넷 연결을 확인하세요." "Could not download Wine. Check the internet connection.")"; exit 1; fi
    say "$(t "Wine 업데이트를 확인하지 못해 설치된 버전을 씁니다." "Could not check for Wine updates, using the installed version.")"
  fi
  if ! get_kakaotalk; then
    kill_wine
    if [ ! -f "$exe" ]; then say "$(t "카카오톡을 설치하지 못했습니다. 인터넷 연결과 디스크 공간을 확인하세요." "Could not install KakaoTalk. Check the internet connection and disk space.")"; exit 1; fi
    say "$(t "카카오톡 업데이트를 확인하지 못해 설치된 버전으로 시작합니다." "Could not check for KakaoTalk updates, starting the installed version.")"
  fi
  set_look || say "$(t "글꼴 설정을 적용하지 못했습니다." "Could not apply the font settings.")"
}

# 카카오톡에 Windows가 종료된다고 알려 저장할 시간을 준 뒤 끝낸다.
finish() {
  trap '' TERM INT
  timeout 3 "$wine" wineboot --end-session >/dev/null 2>&1 || true
  kill_wine
  exit 0
}

run() {
  # 설치 프로그램이 넣은 자동 실행을 뺀다. 남겨 두면 두 개가 함께 뜬다.
  sed -i '/^"KakaoTalk"=.*-bystartup/d' "$WINEPREFIX/user.reg"
  trap finish TERM INT
  cd "$HOME"
  # 접속한 모니터의 배율로 그린다. 크게 그려야 고해상도 모니터에서 흐려지지 않는다.
  timeout 30 "$wine" reg add 'HKCU\Control Panel\Desktop' /v LogPixels /t REG_DWORD /d "${APP_DPI:-96}" /f >/dev/null 2>&1 || true
  setsid "$wine" "$exe" &
  main=$!
  # 한글처럼 키보드에 없는 글자는 도우미가 넣는다.
  while :; do socat "UNIX-CONNECT:/run/rb-open/$APP_ID/im.sock" "EXEC:$wine /usr/lib/remote-browser/rb-type.exe" 2>/dev/null || true; sleep 1; done &
  # 파일 선택 창은 도우미가 사용자의 브라우저에서 고르게 넘긴다.
  # Wine은 상위 폴더의 목록을 모두 볼 수 있어야 파일을 찾으므로 C:\files로 바로 이어 준다.
  if [ -n "${RB_FILES:-}" ]; then
    ln -sfn "$RB_FILES" "$WINEPREFIX/drive_c/files"
    while :; do socat "UNIX-CONNECT:/run/rb-open/$APP_ID/files.sock" "EXEC:$wine /usr/lib/remote-browser/rb-files.exe" 2>/dev/null || true; sleep 1; done &
  fi
  code=0
  wait "$main" || code=$?
  # 스스로 업데이트할 때는 다른 프로그램으로 바뀌었다가 다시 켜진다.
  sleep 2 & wait $! || true
  while alive; do sleep 1 & wait $! || true; done
  kill_wine
  exit "$code"
}

case "${1:-}" in
  update) update ;;
  run) run ;;
  folder) # 폴더 창을 연다. Windows가 아는 주소로 바꾼다
    exec "$wine" explorer.exe "C:$(printf %s "${2#"$WINEPREFIX/drive_c"}" | tr / '\\')" ;;
  show) exec "$wine" "$exe" ;;
  *) echo "kakaotalk update | run | show | folder" >&2; exit 2 ;;
esac
