#!/bin/bash
# apt 저장소 서명 키를 한 번만 만들고 GitHub Secrets에 등록한다.
# 사용법: packaging/setup-signing-key.sh <계정/저장소>
set -euo pipefail
umask 077
repo=${1:?사용법: packaging/setup-signing-key.sh <계정/저장소>}
dir=${XDG_CONFIG_HOME:-$HOME/.config}/remote-browser-signing
file=$dir/private-key.asc

if [ ! -s "$file" ]; then
  mkdir -p "$dir"
  GNUPGHOME=$(mktemp -d)
  export GNUPGHOME
  trap 'gpgconf --kill all; rm -rf "$GNUPGHOME"' EXIT
  gpg --batch --quiet --passphrase '' --quick-gen-key "remote-browser apt repository" rsa4096 sign never
  gpg --batch --armor --export-secret-keys > "$file.tmp"
  mv "$file.tmp" "$file"
  echo "서명 키를 만들었습니다."
else
  echo "이미 만든 서명 키를 사용합니다."
fi
gh secret set APT_SIGNING_KEY --repo "$repo" < "$file"
echo
echo "GitHub에 등록했습니다. 아래 파일을 USB나 비밀번호 관리자에 꼭 백업하세요."
echo "  $file"
echo "잃어버리면 모든 사용자가 키를 다시 등록해야 하고, 유출되면 가짜 업데이트가 배포될 수 있습니다."
