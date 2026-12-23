#!/bin/sh
# Installs a release of ax and AX Studio, after checking the checksums:
# sh axtools.sh VERSION DIRECTORY
set -eu
mkdir -p "$2"
cd "$(mktemp -d)"
for tool in google/ax:ax agentexecutor/studio:ax-studio; do
  release=https://github.com/${tool%:*}/releases/download/$1
  name=${tool#*:}
  file=${name}_darwin_arm64.tar.gz
  curl -fsSLO "$release/$file"
  curl -fsSL -o "$name.sums" "$release/checksums.txt"
  grep " $file\$" "$name.sums" | shasum -a 256 -c -
  tar -xzf "$file" "$name"
  install -m 0755 "$name" "$2/$name"
done
