#!/usr/bin/env bash
#
# Bring up a throwaway Forgejo in Docker and print the environment the live test suites need.
#
#   eval "$(.scripts/testenv.sh up)"   # a fresh Forgejo with one administrator
#   .scripts/testenv.sh down           # stop and remove what this script started
#   .scripts/testenv.sh logs           # what the server wrote
#   .scripts/testenv.sh spec           # the API document a fresh server serves, on stdout
#
# The server is named with a marker made up for this run, which it shows as its page title: the suites read it back and refuse to run anywhere that
# does not show it, so they never write to a Forgejo of anyone's.
#
# Settings Forgejo comes with switched off are switched on, so their tools can be tried: repository flags, quotas, federation (the server's usage
# figures), git hooks, and mirrors of an address on its own network, which is how a suite mirrors one repository of the server into another.
#
# This script only does what forgejo-mcp cannot: run the container and make the first administrator, which Forgejo's API cannot. The rest - a token,
# users, organizations, repositories - is the suites' job, through the client and the tools, so they are exercised rather than bypassed.
#
# Only Forgejo's own port is published, and only on this machine.

set -euo pipefail

here="$(dirname "${BASH_SOURCE[0]}")"

# the image the client is built for, from api-defs/forgejo-swagger.pin, so the tests run that server and not whatever is newest; make spec-refresh
# moves the pin
IMAGE="${FORGEJO_TEST_IMAGE:-$(sed -n 's/^image=//p' "${here}/../api-defs/forgejo-swagger.pin")}"
# every container is named from the prefix, so two suites can each have one
PREFIX="${FORGEJO_TEST_CONTAINER:-forgejo-mcp-test}"
PORT="${FORGEJO_TEST_PORT:-14500}"
URL="http://127.0.0.1:${PORT}"
# the administrator made here: made up, and good for nothing but this server
USERNAME="forgejo-mcp-test"
PASSWORD="forgejo-mcp-test-password"

need() {
  for tool in "$@"; do
    command -v "$tool" >/dev/null || { echo "testenv: $tool is required" >&2; exit 1; }
  done
}

is_running() {
  [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" = "true" ]
}

# pull_image fetches the image when this machine does not have it. An image already here is used as it is: docker pull it to test a newer one.
pull_image() {
  docker image inspect "$1" >/dev/null 2>&1 && return 0
  docker pull -q "$1" >/dev/null || {
    echo "testenv: could not pull $1" >&2
    exit 1
  }
}

# marker is a name for this run alone
marker() {
  echo "forgejo-mcp-test-$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')"
}

# start_server runs Forgejo on the port given, named with the marker given, its database in the container and gone with it
start_server() {
  local name="$1" port="$2" marker="$3"
  docker run -d --name "$name" -p "127.0.0.1:${port}:3000" \
    -e "FORGEJO____APP_NAME=${marker}" \
    -e "FORGEJO__server__ROOT_URL=http://127.0.0.1:${port}/" \
    -e FORGEJO__server__DISABLE_SSH=true \
    -e FORGEJO__security__INSTALL_LOCK=true \
    -e FORGEJO__security__DISABLE_GIT_HOOKS=false \
    -e FORGEJO__database__DB_TYPE=sqlite3 \
    -e FORGEJO__repository__ENABLE_FLAGS=true \
    -e FORGEJO__quota__ENABLED=true \
    -e FORGEJO__federation__ENABLED=true \
    -e FORGEJO__migrations__ALLOW_LOCALNETWORKS=true \
    "$IMAGE" >/dev/null
}

# wait_server waits for the API to answer, which it does a few seconds after the container starts
wait_server() {
  local name="$1" url="$2"
  for _ in $(seq 1 90); do
    if curl -sf "${url}/api/v1/version" >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  echo "testenv: ${name} did not answer on ${url} within 90s" >&2
  docker logs --tail 40 "$name" >&2 || true
  exit 1
}

# make_admin makes the first administrator, with Forgejo's own command, as the user Forgejo runs as
make_admin() {
  docker exec -u git "$PREFIX" forgejo admin user create --admin --username "$USERNAME" --password "$PASSWORD" --email "${USERNAME}@example.com" --must-change-password=false >/dev/null
}

print_env() {
  local marker="$1"
  # everything a person reads goes to stderr: stdout is what eval takes
  echo "testenv: ${PREFIX} up (${IMAGE}) on ${URL}" >&2
  echo "export FORGEJO_SERVER='${URL}'"
  echo "export FORGEJO_TEST_CONTAINER='${PREFIX}'"
  echo "export FORGEJO_TEST_MARKER='${marker}'"
  echo "export FORGEJO_TEST_USER='${USERNAME}'"
  echo "export FORGEJO_TEST_PASSWORD='${PASSWORD}'"
}

up() {
  need docker curl od
  down >/dev/null 2>&1 || true
  pull_image "$IMAGE"

  local marker
  marker="$(marker)"
  start_server "$PREFIX" "$PORT" "$marker"
  wait_server "$PREFIX" "$URL"
  make_admin
  print_env "$marker"
}

# down removes the server and its data, and a runner a suite started beside it, by their own names, and nothing else
down() {
  need docker
  docker rm -f -v "${PREFIX}-runner" "$PREFIX" >/dev/null 2>&1 || true
}

# spec prints the API document a fresh server of the image serves, byte for byte, from a server started for it alone and removed again, on a name
# and port of its own so it can be asked while a suite runs
spec() {
  need docker curl od
  local name="${PREFIX}-spec" port="$((PORT + 200))"
  pull_image "$IMAGE"
  docker rm -f -v "$name" >/dev/null 2>&1 || true
  start_server "$name" "$port" "$(marker)"
  trap 'docker rm -f -v "'"$name"'" >/dev/null 2>&1 || true' EXIT
  wait_server "$name" "http://127.0.0.1:${port}"
  curl -sf "http://127.0.0.1:${port}/swagger.v1.json"
}

logs() {
  need docker
  is_running "$PREFIX" || return 0
  echo "==> ${PREFIX}" >&2
  docker logs --tail 200 "$PREFIX" >&2 || true
}

case "${1:-up}" in
  up) up ;;
  down) down ;;
  logs) logs ;;
  spec) spec ;;
  *)
    echo "usage: $0 up | down | logs | spec" >&2
    exit 1
    ;;
esac
