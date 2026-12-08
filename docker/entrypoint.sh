#!/bin/bash
set -eu

chmod 0755 /tmp /var/tmp /run/lock /dev/shm /dev/mqueue
export TMPDIR=/run/omo-webchat/tmp

if [ "${1:-}" = "omo-webchat" ]; then
  shift
  exec setpriv --reuid webchat --regid omo-webchat --init-groups omo-webchat "$@"
fi

STATE_DIR=${TH_STATE_DIR:-/var/lib/omo-webchat}
HOMES_DIR=${TH_HOMES_DIR:-/home/omo}
ROOT_DIR=${TH_ROOT:-/projects}
SOCKET_PATH=${TH_SUPERVISOR_SOCKET:-/run/omo-webchat/supervisor.sock}
UID_RANGE=${TH_UID_RANGE:-20000-59999}
LEGACY_AGENT_DIR=${TH_LEGACY_AGENT_DIR:-}

chown webchat:omo-webchat "$STATE_DIR"
chown root:omo-webchat "$HOMES_DIR" "$ROOT_DIR"
# Engine users need execute-only traversal to reach ACL-controlled shared resources;
# private state files remain owner-only and the state directory cannot be listed.
chmod 0711 "$STATE_DIR"
chmod 0711 "$HOMES_DIR" "$ROOT_DIR"
# The server pins project parents with os.OpenRoot and creates project folders;
# engine users remain execute-only here so they cannot list project names.
if ! setfacl -m u:webchat:rwx "$ROOT_DIR"; then
  echo "failed to configure the project root ACL for the webchat server" >&2
  exit 1
fi

export SOCKET_PATH STATE_DIR HOMES_DIR ROOT_DIR LEGACY_AGENT_DIR UID_RANGE
umask 077
node -e '
const [uidMin, uidMax] = process.env.UID_RANGE.split("-").map(Number);
process.stdout.write(JSON.stringify({
  socketPath: process.env.SOCKET_PATH,
  serverUser: "webchat",
  homesDir: process.env.HOMES_DIR,
  rootDir: process.env.ROOT_DIR,
  stateDir: process.env.STATE_DIR,
  legacyAgentDir: process.env.LEGACY_AGENT_DIR,
  uidMin,
  uidMax,
  omoBinary: "/usr/local/bin/omo",
  envPassthrough: ["HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"]
}, null, 2) + "\n");
' > /etc/omo-webchat/supervisor.json
chown root:omo-webchat /etc/omo-webchat/supervisor.json
chmod 0640 /etc/omo-webchat/supervisor.json

server_pid=
supervisor_pid=
sleep_pid=

terminate_children() {
  local exit_code=$1
  trap - INT TERM
  for pid in "$server_pid" "$supervisor_pid" "$sleep_pid"; do
    if [ -n "$pid" ]; then
      kill -TERM "$pid" 2>/dev/null || true
    fi
  done
  for pid in "$server_pid" "$supervisor_pid" "$sleep_pid"; do
    if [ -n "$pid" ]; then
      wait "$pid" 2>/dev/null || true
    fi
  done
  printf 'process table after child reap:\n' >&2
  ps -eo pid,ppid,stat,comm >&2
  zombie_count=$(ps -eo stat | grep -c '^Z' || true)
  printf 'ps -eo stat | grep -c "^Z": %s\n' "$zombie_count" >&2
  exit "$exit_code"
}

trap 'terminate_children 143' TERM
trap 'terminate_children 130' INT

/usr/local/bin/omo-webchat-supervisor --config /etc/omo-webchat/supervisor.json &
supervisor_pid=$!
printf '%s\n' "$supervisor_pid" > /run/omo-webchat/supervisor.pid

attempt=0
while [ ! -S "$SOCKET_PATH" ]; do
  attempt=$((attempt + 1))
  if [ "$attempt" -ge 100 ]; then
    echo "timed out waiting for omo-webchat-supervisor socket" >&2
    terminate_children 1
  fi
  sleep 0.1 &
  sleep_pid=$!
  set +e
  wait -n -p exited_pid "$supervisor_pid" "$sleep_pid"
  wait_status=$?
  set -e
  if [ "${exited_pid:-}" = "$sleep_pid" ]; then
    sleep_pid=
  fi
  if [ "${exited_pid:-}" = "$supervisor_pid" ]; then
    echo "omo-webchat-supervisor exited before creating its socket (status $wait_status)" >&2
    terminate_children 1
  fi
done

export HOME=/var/lib/omo-webchat
set -- --multi-user --host 0.0.0.0 --homes-dir "$HOMES_DIR" --root "$ROOT_DIR" \
  --uid-range "$UID_RANGE" --state-dir "$STATE_DIR" --supervisor-socket "$SOCKET_PATH" "$@"
if [ -n "$LEGACY_AGENT_DIR" ]; then
  set -- "$@" --legacy-agent-dir "$LEGACY_AGENT_DIR"
fi
setpriv --reuid webchat --regid omo-webchat --init-groups omo-webchat "$@" &
server_pid=$!

set +e
wait -n -p exited_pid "$supervisor_pid" "$server_pid"
wait_status=$?
set -e
printf 'omo-webchat child exited: pid=%s status=%s; stopping sibling\n' "${exited_pid:-unknown}" "$wait_status" >&2
terminate_children 1
