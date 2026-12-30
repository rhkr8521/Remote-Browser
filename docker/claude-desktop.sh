#!/bin/sh
# 샌드박스를 만들 수 없는 환경에서만 끈다. 앱은 Chrome과 다른 사용자라 그래도 분리되어 있다.
unshare -U true 2>/dev/null || set -- --no-sandbox "$@"
exec "$HOME/.local/lib/claude-desktop/claude-desktop" "$@"
