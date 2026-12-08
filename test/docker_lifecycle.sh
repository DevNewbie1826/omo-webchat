#!/bin/bash
# Local behavioral check: build the image, then run test/docker_lifecycle.sh [image].
set -euo pipefail

image=${1:-omo-webchat:dev}
suffix="task36-lifecycle-$$"
containers=()

cleanup() {
  for name in "${containers[@]}"; do
    docker rm -f -v "$name" >/dev/null 2>&1 || true
  done
  rm -f "/tmp/${suffix}-supervisor.ps" "/tmp/${suffix}-server.ps" "/tmp/${suffix}-term.ps"
}
trap cleanup EXIT

start_container() {
  local name=$1
  containers+=("$name")
  docker run -d --name "$name" \
    -e TH_PASSWORD=lifecycle-check \
    -e TH_PUBLIC_URL=https://chat.example.test \
    -e TH_OIDC_ISSUER=https://idp.invalid \
    -e TH_OIDC_CLIENT_ID=lifecycle-check \
    -e TH_OIDC_CLIENT_SECRET=lifecycle-check \
    "$image" >/dev/null
  for _ in $(seq 1 60); do
    if docker exec "$name" node -e "fetch('http://127.0.0.1:8080/').then(r => process.exit(r.ok ? 0 : 1)).catch(() => process.exit(1))" >/dev/null 2>&1; then
      return
    fi
    if [ "$(docker inspect -f '{{.State.Status}}' "$name")" != running ]; then
      docker logs "$name" >&2
      echo "$name exited before becoming ready" >&2
      return 1
    fi
    sleep 1
  done
  docker logs "$name" >&2
  echo "$name did not become ready within 60 seconds" >&2
  return 1
}

wait_for_exit() {
  local name=$1
  for _ in $(seq 1 30); do
    if [ "$(docker inspect -f '{{.State.Status}}' "$name")" = exited ]; then
      return
    fi
    sleep 0.5
  done
  docker logs "$name" >&2
  echo "$name did not exit within 15 seconds" >&2
  return 1
}

assert_reaped_process_table() {
  local name=$1
  local log
  log=$(docker logs "$name" 2>&1)
  printf '%s\n' "$log" | grep -F 'ps -eo stat | grep -c "^Z": 0'
  printf '%s\n' "$log" | awk '
    /process table after child reap:/ { capture=1; next }
    capture { print }
  ' | tee "/tmp/${suffix}-${name}.ps"
  awk '
    NR == 1 { if ($1 != "PID" || $2 != "PPID" || $3 != "STAT") exit 1; next }
    $3 ~ /^Z/ { zombie=1 }
    END { if (NR < 1 || zombie) exit 1 }
  ' "/tmp/${suffix}-${name}.ps"
  rm -f "/tmp/${suffix}-${name}.ps"
}

supervisor_container="${suffix}-supervisor"
start_container "$supervisor_container"
bash test/docker_write_boundary.sh "$supervisor_container"
docker exec "$supervisor_container" sh -c 'kill -TERM "$(cat /run/omo-webchat/supervisor.pid)"'
wait_for_exit "$supervisor_container"
test "$(docker inspect -f '{{.State.ExitCode}}' "$supervisor_container")" -eq 1
assert_reaped_process_table "$supervisor_container"
printf 'PASS supervisor death: exited and reaped all children\n'

server_container="${suffix}-server"
start_container "$server_container"
docker exec "$server_container" sh -c 'pid=$(ps -eo pid,comm | awk '\''$2 == "omo-webchat" { print $1; exit }'\''); test -n "$pid"; kill -TERM "$pid"'
wait_for_exit "$server_container"
test "$(docker inspect -f '{{.State.ExitCode}}' "$server_container")" -eq 1
assert_reaped_process_table "$server_container"
printf 'PASS server death: exited and reaped all children\n'

term_container="${suffix}-term"
start_container "$term_container"
docker stop --time 20 "$term_container" >/dev/null
test "$(docker inspect -f '{{.State.ExitCode}}' "$term_container")" -eq 143
assert_reaped_process_table "$term_container"
printf 'PASS docker stop: exit 143 and no zombie processes\n'
