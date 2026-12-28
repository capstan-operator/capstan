#!/bin/sh
set -u
module=$(go list -m)
paths=$(awk '/^paths:/{s=1;next} /^[^ \t]/{s=0} s&&NF{print $1}' UPSTREAM)
owned=
for pkg in $(go list ./...); do
  rel=${pkg#"$module"/}
  skip=
  for p in $paths; do
    case "$rel" in
      "$p" | "$p"/*) skip=1 ;;
    esac
  done
  [ -n "$skip" ] || owned="$owned $pkg"
done
status=0
diff=$(go fix -omitzero=false -diff $owned) || status=$?
if [ -n "$diff" ]; then
  echo "$diff"
  echo "go fix would change Capstan-owned code: run go fix -omitzero=false on those packages and commit"
  exit 1
fi
exit "$status"
