#!/bin/bash
set -euo pipefail

container=${1:?usage: docker_write_boundary.sh container}
source_root=$(cd "$(dirname "$0")/.." && pwd)
queue="task36-$(date +%s)-$$"
docker cp "$source_root/test/docker_mqueue_probe.mjs" "$container:/tmp/docker_mqueue_probe.mjs"

docker exec "$container" sh -eu -c '
  for entry in "21001:omo-u-aaaaaaaaaa" "21002:omo-u-bbbbbbbbbb"; do
    uid=${entry%%:*}
    name=${entry#*:}
    if ! getent passwd "$name" >/dev/null; then
      useradd --uid "$uid" --no-create-home --home-dir "/home/omo/$name" --shell /bin/bash "$name"
      install -d -o "$name" -g "$name" -m 0700 "/home/omo/$name" "/home/omo/$name/.tmp"
    fi
  done
'

violations=0
scan_account() {
  local account=$1
  shift
  local unexpected
  unexpected=$(docker exec --user "$account" "$container" bash -c '
    find / -type d -writable -print 2>/dev/null | while IFS= read -r path; do
      allowed=0
      for root in "$@"; do
        case "$path" in "$root"|"$root"/*) allowed=1 ;; esac
      done
      if [ "$allowed" -eq 0 ]; then
        probe="$path/.task36-writable-scan-$$"
        if touch "$probe" 2>/dev/null; then
          rm -f "$probe"
          printf "%s\n" "$path"
        fi
      fi
    done
  ' _ "$@")
  if [ -n "$unexpected" ]; then
    printf 'account %s can write outside allowed paths %s:\n%s\n' "$account" "$*" "$unexpected" >&2
    violations=1
  fi
}

# The plan allows webchat's state/private temp paths and each engine's own HOME.
assert_writable() {
  local account=$1
  local path=$2
  local probe="$path/.task36-allowed-write-$$"
  docker exec --user "$account" "$container" touch "$probe"
  docker exec --user "$account" "$container" rm "$probe"
}

scan_account webchat /var/lib/omo-webchat /run/omo-webchat/tmp
assert_writable webchat /var/lib/omo-webchat
assert_writable webchat /run/omo-webchat/tmp
while IFS=: read -r account _ uid _ _ home _; do
  if [[ "$account" == omo-u-* ]] && [ "$uid" -ge 20000 ] && [ "$uid" -le 59999 ]; then
    scan_account "$account" "$home"
    assert_writable "$account" "$home"
    assert_writable "$account" "$home/.tmp"
  fi
done < <(docker exec "$container" getent passwd)
for account in webchat omo-u-aaaaaaaaaa omo-u-bbbbbbbbbb; do
  if docker exec --user "$account" "$container" touch "/dev/mqueue/$queue" 2>/dev/null; then
    docker exec "$container" rm -f "/dev/mqueue/$queue"
    printf 'account %s created a POSIX message queue with touch\n' "$account" >&2
    violations=1
  fi
  if docker exec --user "$account" "$container" bun /tmp/docker_mqueue_probe.mjs create "/$queue" 2>/dev/null; then
    printf 'account %s created a POSIX message queue with mq_open\n' "$account" >&2
    violations=1
    docker exec "$container" rm -f "/dev/mqueue/$queue"
  fi
done

if docker exec --user omo-u-aaaaaaaaaa "$container" bun /tmp/docker_mqueue_probe.mjs create "/$queue" 2>/dev/null; then
  if docker exec --user omo-u-bbbbbbbbbb "$container" sh -c \
    'bun /tmp/docker_mqueue_probe.mjs receive "$1"' _ "/$queue" | grep -Fq engine-a-secret; then
    printf 'engine B received engine A message through POSIX mqueue\n' >&2
    violations=1
  fi
fi
docker exec "$container" rm -f "/dev/mqueue/$queue" 2>/dev/null || true
if [ "$violations" -ne 0 ]; then
  exit 1
fi

printf 'PASS writable-directory scan and POSIX mqueue isolation for webchat and engine users\n'
