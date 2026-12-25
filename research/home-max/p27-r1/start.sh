#!/bin/bash
set -o pipefail
cd "$(dirname "$0")" || exit 1
umask 077
if [ "$#" -lt 1 ] || [ "$#" -gt 1 ]; then
  echo '用法：bash start.sh 音箱IP'
  exit 2
fi
: >p27-start.log || exit 1
touch .p27-start
echo 'P27 先预检，暂不录音。若无进展，在本目录另开终端运行 bash diagnose.sh。'
{
  if ! shasum -a 256 -c SHA256SUMS; then
    echo '校验失败，请重新解压原包。'
    exit 1
  fi
  if [ ! -x ./run ] || [ ! -x ./probe ]; then
    echo '缺少执行权限，请用 Mac 自带归档工具重新解压。'
    exit 1
  fi
  echo '请保持开盖。如系统询问本地网络权限，请按意愿授权。'
  caffeinate -i ./run "$@"
} 2>&1 | tee p27-start.log
rc=$?
if [ "$rc" -ne 0 ]; then
  echo '测试未正常结束，请保留已有录音。正在收集诊断。'
  bash diagnose.sh
fi
exit "$rc"
