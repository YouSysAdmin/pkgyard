#!/usr/bin/env bash
# What every end to end script shares, sourced by them: a server on this machine against a fresh database on the
# dev Postgres (task dev-up), an administrator, a CLI token, a project named demo and an access token reading it. It
# sets work, api, token, reader, cli, host and port, and stops the server on exit unless PKGYARD_E2E_KEEP=1.
# shellcheck disable=SC2034 # the variables are the sourcing script's.

port=${PKGYARD_E2E_PORT:-3320}
pg_port=${PKGYARD_PG_PORT:-5532}
db=pkgyard_e2e
host=${E2E_HOST:-host.docker.internal}
work=$(mktemp -d)
server_pid=""

cleanup() {
  if [ -n "$server_pid" ] && [ "${PKGYARD_E2E_KEEP:-}" != "1" ]; then
    kill "$server_pid" 2>/dev/null || true
  fi

  rm -rf "$work"
}
trap cleanup EXIT

say() { printf '==> %s\n' "$*"; }

say "fresh database $db"
docker compose exec -T postgres psql -U pkgyard -d postgres -v ON_ERROR_STOP=1 -q \
  -c "DROP DATABASE IF EXISTS $db WITH (FORCE)" -c "CREATE DATABASE $db OWNER pkgyard"

say "build"
go build -o "$work/pkgyard-server" ./cmd/pkgyard-server
go build -o "$work/pkgyard" ./cmd/pkgyard

export PKGYARD_DATABASE_DSN="postgres://pkgyard:pkgyard@localhost:$pg_port/$db?sslmode=disable"
export PKGYARD_AUTH_JWT_SECRET=e2e-only-jwt-secret-not-for-production
export PKGYARD_CRYPTO_ENCRYPTION_KEY=e2e-only-encryption-key-not-for-production-32
export PKGYARD_SERVER_ADDR=0.0.0.0:$port
export PKGYARD_SERVER_PUBLIC_URL=http://$host:$port
export PKGYARD_STORAGE_FS_PATH=$work/blobs
export PKGYARD_PUBLISH_DEBOUNCE=0s
export PKGYARD_LOGGING_FORMAT=text

say "server on :$port"
"$work/pkgyard-server" serve --init >"$work/server.log" 2>&1 &
server_pid=$!
for _ in $(seq 1 50); do curl -sf "http://127.0.0.1:$port/healthz" >/dev/null && break; sleep 0.2; done

"$work/pkgyard-server" set-password --email admin@example.com --password e2e-password-0123 >/dev/null

say "sign in and make a CLI token"
api=http://127.0.0.1:$port
curl -sf -c "$work/cookies" -H 'Content-Type: application/json' \
  -d '{"email":"admin@example.com","password":"e2e-password-0123"}' "$api/app/api/auth/login" >/dev/null
token=$(curl -sf -b "$work/cookies" -H 'Content-Type: application/json' -d '{}' "$api/app/api/auth/cli-token" |
  sed -E 's/.*"token":"([^"]+)".*/\1/')
curl -sf -b "$work/cookies" -H 'Content-Type: application/json' -d '{"name":"demo"}' "$api/api/v1/projects" >/dev/null

export PKGYARD_SERVER=$api PKGYARD_TOKEN=$token PKGYARD_PROJECT=demo
cli="$work/pkgyard"

# reader is an access token that reads the project's repositories, what the containers use for a private one.
reader=$("$cli" token create machines 2>/dev/null)

# wait_for blocks until the repository serves path, which the publisher writes, with the token.
wait_for() {
  local repo=$1 path=$2 code
  for i in $(seq 1 50); do
    code=$(curl -s -o /dev/null -w '%{http_code}' -u "t:$token" "$api/r/demo/$repo/$path")
    [ "$code" = 200 ] && return 0
    [ "$i" = 50 ] && { cat "$work/server.log"; echo "no $path in $repo" >&2; exit 1; }
    sleep 0.2
  done
}

# in_container runs a script in a container of image that reaches the server as host, linux/amd64 unless
# E2E_PLATFORM names another, with bash or the shell E2E_SHELL names for an image without one.
in_container() {
  local image=$1 script=$2
  shift 2
  docker run --rm --platform "${E2E_PLATFORM:-linux/amd64}" --add-host="$host:host-gateway" "$@" "$image" \
    "${E2E_SHELL:-bash}" -euc "$script"
}

# setup_steps prints what pkgyard repo setup gives for its arguments, the reader token written in and the install
# step left out, after a sudo that runs its command, the containers run as root. A machine is set up with exactly
# what the console and the CLI tell a person to run.
setup_steps() {
  printf 'sudo() { "$@"; }\n'
  "$cli" repo setup "$@" --token "$reader" | awk '/^# [0-9]+\. Install$/ {exit} {print}'
}
