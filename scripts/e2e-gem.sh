#!/usr/bin/env bash
# gem mirror end to end: a private gem repository mirroring rubygems.org, through a forwarding upstream on this machine
# the script can take down. A Ruby container sets Bundler up as repo setup says (mirror and fallback_timeout, the
# token) and installs a Gemfile whose source stays rubygems.org. Then the upstream goes down and the cache is stale,
# and a new machine still installs from the mirror. Last, with the mirror itself unreachable, Bundler falls back to
# rubygems.org on its own. A private source then takes gem push, and installs with Bundler and with gem install.
# Needs the internet. See e2e-lib.sh.
set -euo pipefail

image=${PKGYARD_E2E_IMAGE:-ruby:3.3-slim}
forward_port=${PKGYARD_E2E_FORWARD_PORT:-3321}
# The forwarding upstream is on this machine.
export PKGYARD_MIRROR_ALLOW_PRIVATE=true
# shellcheck source=scripts/e2e-lib.sh
. "$(dirname "$0")/e2e-lib.sh"

say "a forwarding upstream to rubygems.org on :$forward_port"
python3 -I "$(dirname "$0")/e2e-forward.py" "$forward_port" https://rubygems.org &
forward_pid=$!
trap 'kill $forward_pid 2>/dev/null || true; cleanup' EXIT
for _ in $(seq 1 50); do curl -sf -o /dev/null "http://127.0.0.1:$forward_port/info/rack" && break; sleep 0.2; done

"$cli" repo create gems --type gem --upstream "http://127.0.0.1:$forward_port" >/dev/null

gemfile='source "https://rubygems.org"
gem "rack"
gem "rake"'
install="mkdir -p /app && cd /app && printf '%s\n' '$gemfile' >Gemfile
  bundle install --quiet
  bundle exec ruby -e 'require \"rack\"; puts \"rack \" + Rack.release'"

say "install through the mirror, the Gemfile's source unchanged"
in_container "$image" "
  $(setup_steps gems)
  $install
  bundle update --all --quiet
  echo installed through the mirror, and updated with what it had
"

# The second run holds a copy of the index, so it asks for what was appended or only whether it changed.
grep -Eq 'request.path=/r/demo/gems/versions .*response.status=(206|304)' "$work/server.log" ||
  { grep 'gems/versions' "$work/server.log" | head -5; echo "Bundler never appended to its copy of versions" >&2; exit 1; }

cached=$(docker compose exec -T postgres psql -U pkgyard -d "$db" -tAc \
  "SELECT count(*) FILTER (WHERE path LIKE 'gems/rack-%'), count(*) FILTER (WHERE path = 'versions') FROM upstream_cache")
[ "$cached" = "1|1" ] || { echo "the cache holds rack and versions as $cached, not 1|1" >&2; exit 1; }

say "the upstream down and the cache stale, a new machine still installs"
kill $forward_pid
docker compose exec -T postgres psql -U pkgyard -d "$db" -qc "UPDATE upstream_cache SET expires_at = now() - interval '1 hour'"
in_container "$image" "
  $(setup_steps gems)
  $install
  echo installed from what the mirror had
"
grep -q 'served what was cached' "$work/server.log" || { echo "the stale copy was not what served" >&2; exit 1; }

say "the mirror unreachable, Bundler falls back to rubygems.org within the timeout"
in_container "$image" "
  bundle config set --global mirror.https://rubygems.org http://$host:1/
  bundle config set --global mirror.https://rubygems.org.fallback_timeout 3
  $install
  echo installed from rubygems.org itself
"

say "a private gem source: gem push with a write token, Bundler with a read one"
"$cli" repo create acme-gems --type gem >/dev/null
writer=$("$cli" token create gem-ci --permission write --repo acme-gems 2>/dev/null)
source="http://$host:$port/r/demo/acme-gems/"
# The token line is what repo setup gives, the Gemfile is written here, its step is a file, not a command.
in_container "$image" "
  $("$cli" repo setup acme-gems --token "$writer" | grep 'gem push' | sed 's#<gem>.gem#/fixtures/hello-pkgyard-1.3.0.gem#')
  $("$cli" repo setup acme-gems --token "$reader" | grep '^bundle config')
  mkdir -p /app && cd /app
  printf '%s\n' 'source \"https://rubygems.org\"' 'source \"$source\" do' '  gem \"hello-pkgyard\"' 'end' >Gemfile
  bundle install --quiet
  bundle exec ruby -e 'require \"hello_pkgyard\"; puts HelloPkgyard.hi' | grep -qx 'hello from a private gem'
  echo installed the private gem with Bundler
" -v "$PWD/internal/domain/gem/testdata:/fixtures:ro"

say "gem install from the private source alone, its dependency installed before from rubygems.org"
in_container "$image" "
  gem install rack
  $("$cli" repo setup acme-gems --token "$reader" | grep '^gem install' | sed 's#<gem>#hello-pkgyard#')
  ruby -e 'require \"hello_pkgyard\"; puts HelloPkgyard.hi' | grep -qx 'hello from a private gem'
  gem list rack | grep -q '^rack '
  echo installed the private gem with gem install
" || { grep 'acme-gems' "$work/server.log" | grep -o 'request.method=[A-Z]* .*request.path=[^ ]*\|response.status=[0-9]*' | tail -20; exit 1; }
grep -q 'request.path=/r/demo/acme-gems/quick/Marshal.4.8/hello-pkgyard-1.3.0.gemspec.rz .*response.status=200' \
  "$work/server.log" || { echo "gem install never read the specification" >&2; exit 1; }

say "ok"
