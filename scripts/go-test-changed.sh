#!/bin/sh
set -eu
root=$(pwd)
changed=$(for f in "$@"; do echo "$root/$(dirname "$f")"; done | sort -u)
pkgs=$(go list -f '{{.Dir}} {{.ImportPath}}' ./... | grep -v '/operatortest$' | while read -r dir path; do
  echo "$changed" | grep -qxF "$dir" && echo "$path"
done || true)
[ -n "$pkgs" ] || exit 0
go test $pkgs
