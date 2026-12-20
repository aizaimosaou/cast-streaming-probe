#!/bin/bash
set -eu
cd "$(dirname "$0")"
umask 077
name="p21-diagnostic-$(date +%Y%m%d-%H%M%S)"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
{
  date
  uname -sm
  if command -v sw_vers >/dev/null; then sw_vers; fi
  if command -v xcode-select >/dev/null; then xcode-select -p || true; fi
  ls -l run probe || true
  shasum -a 256 -c SHA256SUMS || true
  if [ -f p21-start.log ]; then tail -80 p21-start.log; fi
  current=
  for d in p21-20??????-??????; do
    [ -f "$d/session.log" ] || continue
    if [ -f .p21-start ] && [ .p21-start -nt "$d/session.log" ]; then continue; fi
    current="$d"
  done
  if [ -n "$current" ]; then
    echo "=== $current ==="
    tail -100 "$current/session.log"
    for f in "$current"/*/console "$current"/*/evidence "$current"/*/send.csv "$current"/*/diag.csv; do
      [ -f "$f" ] || continue
      echo "=== $f ==="
      case "$f" in
        *.csv) tail -3 "$f" ;;
        *) tail -12 "$f" ;;
      esac
    done
  fi
} >"$tmp/status.txt" 2>&1
tar -czf "$name.tar.gz" -C "$tmp" status.txt
echo "请回传 $name.tar.gz（含本次诊断日志和局域网地址，无录音）。"
