#!/bin/sh
# 컨테이너를 새로 만들면 호스트 이름이 바뀌어 이전 잠금 파일이 실행을 막는다.
rm -f "$HOME/.config/Claude/SingletonLock" "$HOME/.config/Claude/SingletonSocket" "$HOME/.config/Claude/SingletonCookie"
mkdir -p "$XDG_RUNTIME_DIR" && chmod 700 "$XDG_RUNTIME_DIR"
# 앱이 스스로 저장하는 파일이 이 폴더에 모이게 한다. 여기에 저장한 파일은 사용자의 브라우저로도 보낸다(server/appfiles.go).
mkdir -p "$HOME/Downloads" "$HOME/.config"
# shellcheck disable=SC2016
[ -e "$HOME/.config/user-dirs.dirs" ] || echo 'XDG_DOWNLOAD_DIR="$HOME/Downloads"' > "$HOME/.config/user-dirs.dirs"
cd "$WORKSPACE_DIR" 2>/dev/null || cd "$HOME" || exit 1
# 로그인 정보를 저장할 열쇠고리를 비밀번호 없이 열어 둔다. 파일은 앱 사용자만 읽을 수 있다.
# shellcheck disable=SC2016
exec dbus-run-session -- sh -c 'printf "\n" | gnome-keyring-daemon --unlock --components=secrets >/dev/null 2>&1; exec claude-desktop "$@"' sh "$@"
