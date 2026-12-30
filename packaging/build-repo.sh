#!/bin/bash
# 사용법: packaging/build-repo.sh <deb 폴더> <출력 폴더> <GPG 키 지문>
set -euo pipefail
debs=$1 out=$2 key=$3
mkdir -p "$out/pool/main"
cp "$debs"/*.deb "$out/pool/main/"
cd "$out"
for arch in amd64 arm64 all; do
  d=dists/stable/main/binary-$arch
  mkdir -p "$d"
  apt-ftparchive packages pool/main > "$d/Packages"
  gzip -9nk "$d/Packages"
done
apt-ftparchive \
  -o APT::FTPArchive::Release::Origin=remote-browser \
  -o APT::FTPArchive::Release::Label=remote-browser \
  -o APT::FTPArchive::Release::Suite=stable \
  -o APT::FTPArchive::Release::Codename=stable \
  -o APT::FTPArchive::Release::Architectures="amd64 arm64 all" \
  -o APT::FTPArchive::Release::Components=main \
  release dists/stable > Release.tmp
mv Release.tmp dists/stable/Release
gpg --batch --yes -u "$key" --clearsign -o dists/stable/InRelease dists/stable/Release
gpg --batch --yes -u "$key" -abs -o dists/stable/Release.gpg dists/stable/Release
gpg --export "$key" > key.gpg
