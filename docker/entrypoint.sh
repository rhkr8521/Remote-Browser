#!/bin/sh
# root로 시작해 권한만 정리한다. 밖에서 오는 연결을 받는 문지기는 app, 기본 계정의 Chrome은
# 64001번, 추가한 계정은 64100번부터의 일반 사용자로 실행한다. 화면을 맡는 프로그램은 거기서 1000을 뺀
# 번호로 따로 실행한다(server/supervise.go).
set -e
export LOG_LANG="${LOG_LANG:-${BROWSER_LANG:-ko}}"
off() { case "$(echo "$1" | tr '[:upper:]' '[:lower:]')" in 0 | false | off | no) return 0 ;; esac; return 1; }
t() { case "${LOG_LANG:-ko}" in ko*) echo "$1" ;; *) echo "$2" ;; esac; }
# 다시 시작한 컨테이너에 앱 사용자가 만들어 둔 파일이 남아 있을 수 있어 새로 만든다.
[ "$(id -u)" != 0 ] || rm -rf /tmp/chrome-apt /tmp/runtime-app /tmp/runtime-dev /tmp/runtime-kakao
mkdir -p /tmp/.X11-unix && chmod 1777 /tmp/.X11-unix
export HOME=/home/app XDG_RUNTIME_DIR=/tmp/runtime-app

if [ "$(id -u)" != 0 ]; then
  mkdir -p "$XDG_RUNTIME_DIR" && chmod 700 "$XDG_RUNTIME_DIR"
  exec remote-browser "$@"
fi

mkdir -p "$DATA_DIR" "$XDG_RUNTIME_DIR"
chown app:app "$XDG_RUNTIME_DIR"
chmod 700 "$XDG_RUNTIME_DIR"
# 0.1.11까지는 사용자 번호가 달랐으므로 예전 데이터의 주인을 한 번 바꾼다.
if [ "$(stat -c %u "$DATA_DIR")" != "$(id -u app)" ]; then
  find "$DATA_DIR" -mindepth 1 -maxdepth 1 ! -name chrome ! -name dev ! -name kakao -exec chown -hR app:app {} +
  chown app:app "$DATA_DIR"
fi
# 앱 사용자는 이 폴더를 지나 자기 폴더로만 갈 수 있다. 나머지는 읽지 못한다.
find "$DATA_DIR" -mindepth 1 -maxdepth 1 ! -name chrome ! -name dev ! -name kakao ! -type l -exec chmod go-rwx {} +
chmod 711 "$DATA_DIR"
# 0.7.0까지는 Chrome이 문지기와 같은 사용자였다. 비밀번호 정보를 볼 수 없게 한 번 나눈다.
chrome=64001 screen=63001
[ ! -d "$DATA_DIR/profile" ] || [ "$(stat -c %u "$DATA_DIR/profile")" = "$chrome" ] || chown -hR "$chrome:$chrome" "$DATA_DIR/profile"

if [ $# -eq 0 ] && ! chrome-update; then
  if [ ! -x "$DATA_DIR/chrome/chrome" ]; then
    t "Chrome을 내려받지 못했습니다. 인터넷 연결을 확인하세요." "Could not download Chrome. Check the internet connection."
    exit 1
  fi
  t "Chrome 업데이트를 확인하지 못해 설치된 버전으로 시작합니다." "Could not check for Chrome updates, starting the installed version."
fi

app_groups=--clear-groups
# 앱 하나를 전용 사용자로 실행한다: run_app <앱> <사용자> <uid> <gid> <폴더> <화면> [환경 변수...]
run_app() {
  id=$1 user=$2 u=$3 g=$4 home=$5 display=$6
  shift 6
  # 소켓은 상대쪽 그룹만 접속할 수 있다.
  install -d -o "$u" -g "$screen" -m 2710 "/run/rb-apps/$id"
  install -d -o "$screen" -g "$g" -m 2710 "/run/rb-open/$id"
  # 사용자의 브라우저와 파일을 주고받는 폴더 (server/appfiles.go)
  files=
  if ! off "${FILES:-on}"; then
    files=$DATA_DIR/transfer/$id
    install -d -m 711 "$DATA_DIR/transfer"
    install -d -g "$g" -m 750 "$files"
    rm -rf "$files/up"
    install -d -o "$u" -g "$g" -m 2770 "$files/down"
    install -d -o "$u" -g "$g" -m 2750 "$files/save"
    install -d -o "$screen" -g "$g" -m 2750 "$files/up"
  fi
  # 비밀번호 같은 설정이 넘어가지 않게 환경 변수는 필요한 것만 준다.
  # shellcheck disable=SC2016,SC2086
  setpriv --reuid="$u" --regid="$g" $app_groups --inh-caps=-all --bounding-set=-all --no-new-privs \
    env -i -C "$home" HOME="$home" USER="$user" LOGNAME="$user" SHELL=/bin/bash APP_ID="$id" RB_FILES="$files" \
    PATH="$home/.local/bin:/usr/local/bin:/usr/bin:/bin" LANG=C.UTF-8 TZ="${TZ:-UTC}" \
    LANGUAGE="${BROWSER_LANG:-ko}" DISPLAY="$display" XAUTHORITY="/run/rb-open/$id/Xauthority" XDG_RUNTIME_DIR="/tmp/runtime-$user" \
    BROWSER=xdg-open DEBUG="${DEBUG:-}" LOG_LANG="$LOG_LANG" \
    HTTPS_PROXY="${HTTPS_PROXY:-}" HTTP_PROXY="${HTTP_PROXY:-}" NO_PROXY="${NO_PROXY:-}" "$@" \
    sh -c 'umask 022; while :; do remote-browser apps "$APP_ID"; sleep 2; done' &
}
# Claude는 dev로 실행한다. 연결한 서버 폴더의 주인과
# 번호를 맞춰야 서로 만든 파일을 고칠 수 있다. 관리자(root) 폴더라면 맞추지 않는다.
start_apps() {
  dev=$DATA_DIR/dev uid=1000 gid=1000
  work=${WORKSPACE_DIR:-$dev/workspace}
  if [ -n "${WORKSPACE_DIR:-}" ]; then
    uid=$(stat -c %u "$work") gid=$(stat -c %g "$work")
    if [ "$uid" = 0 ] || { [ "$uid" -ge 63000 ] && [ "$uid" -lt 65000 ]; }; then
      t "연결한 폴더의 주인이 일반 사용자가 아니어서 앱이 파일을 고치지 못할 수 있습니다." "The connected folder is not owned by a regular user, so apps may not be able to change its files."
      uid=1000 gid=1000
    fi
    if [ "$gid" = 0 ] || { [ "$gid" -ge 63000 ] && [ "$gid" -lt 65000 ]; }; then gid=$uid; fi
  fi
  sed -i "s/^dev:x:[0-9]*:[0-9]*:/dev:x:$uid:$gid:/" /etc/passwd
  sed -i "s/^dev:x:[0-9]*:/dev:x:$gid:/" /etc/group
  if [ -L "$dev" ]; then rm "$dev"; fi
  mkdir -p "$dev"
  if [ "$(stat -c %u:%g "$dev")" != "$uid:$gid" ]; then chown -hR "$uid:$gid" "$dev"; fi
  chmod 700 "$dev"
  as_dev="setpriv --reuid=$uid --regid=$gid --clear-groups --inh-caps=-all --bounding-set=-all --no-new-privs"
  # 연결한 폴더도 같은 자리(~/workspace)에서 보이게 하고, 파일 선택 창의 즐겨찾기에 넣는다.
  # shellcheck disable=SC2086,SC2016
  $as_dev env HOME="$dev" sh -c 'cd "$HOME"; if [ -L workspace ]; then rm workspace; fi
    if [ "$1" = "$HOME/workspace" ]; then mkdir -p workspace; else rmdir workspace 2>/dev/null; [ -e workspace ] || ln -s "$1" workspace; fi
    if [ ! -e .config/gtk-3.0/bookmarks ]; then mkdir -p .config/gtk-3.0; echo "file://$HOME/workspace workspace" > .config/gtk-3.0/bookmarks; fi' sh "$work"
  rm -rf /run/rb-apps /run/rb-open
  # GPU로 그리게 설정했으면 GPU 장치를 쓸 수 있는 그룹을 준다.
  if ! off "${CHROME_GPU:-off}"; then
    gids=
    for node in /dev/dri/renderD*; do
      [ -e "$node" ] || continue
      node=$(stat -c %g "$node")
      [ "$node" = 0 ] || gids="$gids${gids:+,}$node"
    done
    [ -z "$gids" ] || app_groups="--groups=$gids"
  fi
  run_app claude dev "$uid" "$gid" "$dev" :1 WORKSPACE_DIR="$work" \
    __EGL_VENDOR_LIBRARY_FILENAMES=/usr/share/glvnd/egl_vendor.d/50_mesa.json __GLX_VENDOR_LIBRARY_NAME=mesa \
    GTK_IM_MODULE=rb GTK_IM_MODULE_FILE=/etc/remote-browser/immodules.cache RB_IM_SOCKET=/run/rb-open/claude/im.sock LD_PRELOAD=/usr/lib/remote-browser/rb-shm.so
  # 카카오톡은 명령을 실행하는 Claude가 대화를 읽지 못하게 다른 사용자로 실행한다.
  if [ "$(dpkg --print-architecture)" = amd64 ]; then
    kakao=$DATA_DIR/kakao
    if [ -L "$kakao" ]; then rm "$kakao"; fi
    install -d -o 64002 -g 64002 -m 700 "$kakao"
    run_app kakao kakao 64002 64002 "$kakao" :2 \
      __EGL_VENDOR_LIBRARY_FILENAMES=/usr/share/glvnd/egl_vendor.d/50_mesa.json __GLX_VENDOR_LIBRARY_NAME=mesa
  fi
  export APPS_READY=1 RB_APP_GIDS="$gid,64002"
}
# 다운로드한 파일을 사용자의 브라우저로 보낼 수 있게 정해진 폴더에 저장하게 한다.
files_policy=/etc/opt/chrome/policies/managed/files.json
# 앱은 명령을 실행할 수 있으므로 로그인을 끄면 함께 끈다.
unset APPS_READY
if [ $# -eq 0 ] && ! off "${APPS:-on}" && ! off "${AUTH:-on}"; then start_apps; fi

unset FILES_READY
rm -f "$files_policy"
if [ $# -eq 0 ] && ! off "${FILES:-on}" && ! off "${AUTH:-on}"; then
  # shellcheck disable=SC2016
  echo '{"DownloadDirectory":"/run/rb/${user_name}/down"}' > "$files_policy"
  export FILES_READY=1
fi

# GPU 장치의 그룹 번호는 PC마다 달라서 실행할 때 확인한다.
groups=$(id -g app)
for dev in /dev/dri/renderD* /dev/video1*; do
  [ -e "$dev" ] || continue
  gid=$(stat -c %g "$dev")
  [ "$gid" = 0 ] || groups="$groups,$gid"
done
if [ $# -eq 0 ]; then
  export RB_GROUPS="${groups#*,}"
  [ "$groups" != "$(id -g app)" ] || RB_GROUPS=
  exec remote-browser
fi
exec setpriv --reuid=app --regid=app --groups="$groups" --inh-caps=-all --bounding-set=-all --no-new-privs remote-browser "$@"
