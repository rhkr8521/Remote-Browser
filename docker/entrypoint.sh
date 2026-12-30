#!/bin/sh
# root로 시작해 권한만 정리한 뒤, 서버와 Chrome은 일반 사용자로 실행한다.
set -e
mkdir -p /tmp/.X11-unix && chmod 1777 /tmp/.X11-unix
export HOME=/home/app XDG_RUNTIME_DIR=/tmp/runtime-app

if [ "$(id -u)" != 0 ]; then
  mkdir -p "$XDG_RUNTIME_DIR" && chmod 700 "$XDG_RUNTIME_DIR"
  exec remote-browser "$@"
fi

mkdir -p "$DATA_DIR" "$XDG_RUNTIME_DIR"
chown app:app "$DATA_DIR" "$XDG_RUNTIME_DIR"
chmod 700 "$DATA_DIR" "$XDG_RUNTIME_DIR"

if [ $# -eq 0 ] && ! chrome-update; then
  if [ ! -x "$DATA_DIR/chrome/chrome" ]; then
    echo "Chrome을 내려받지 못했습니다. 인터넷 연결을 확인하세요."
    exit 1
  fi
  echo "Chrome 업데이트를 확인하지 못해 설치된 버전으로 시작합니다."
fi

# GPU 장치의 그룹 번호는 PC마다 달라서 실행할 때 확인한다.
groups=$(id -g app)
for dev in /dev/dri/renderD* /dev/video1*; do
  [ -e "$dev" ] || continue
  gid=$(stat -c %g "$dev")
  [ "$gid" = 0 ] || groups="$groups,$gid"
done
exec setpriv --reuid=app --regid=app --groups="$groups" --inh-caps=-all --bounding-set=-all --no-new-privs remote-browser "$@"
