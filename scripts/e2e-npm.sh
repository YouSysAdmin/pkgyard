#!/usr/bin/env bash
# npm end to end: a private npm repository holding @acme packages and mirroring registry.npmjs.org, @acme kept from it.
# A Node container set up as repo setup says publishes @acme/hello, which depends on lodash, and tags it. Clean
# machines install it with npm and with yarn classic, lodash coming through the mirror, every tarball from here.
# A name under @acme the repository does not hold is not found, though the upstream is asked nothing. Needs the
# internet. See e2e-lib.sh.
set -euo pipefail

image=${PKGYARD_E2E_IMAGE:-node:22-slim}
# shellcheck source=scripts/e2e-lib.sh
. "$(dirname "$0")/e2e-lib.sh"

"$cli" repo create js --type npm --upstream https://registry.npmjs.org --private-name @acme >/dev/null
writer=$("$cli" token create ci --permission delete --repo js 2>/dev/null)
steps() { "$cli" repo setup js --token "$1" | awk '/^# [0-9]+\. Install/ {exit} {print}'; }

say "publish @acme/hello with npm, as repo setup says with a write token"
in_container "$image" "
  $(steps "$writer")
  mkdir -p /pkg && cd /pkg
  printf '%s' '{\"name\":\"@acme/hello\",\"version\":\"1.0.0\",\"main\":\"index.js\",\"dependencies\":{\"lodash\":\"^4.17.21\"}}' >package.json
  echo 'module.exports = () => require(\"lodash\").kebabCase(\"Hello From Pkgyard\")' >index.js
  npm publish
  npm dist-tag add @acme/hello@1.0.0 stable
  npm dist-tag ls @acme/hello | grep -q 'stable: 1.0.0'
  npm whoami
  sed -i 's/1.0.0/1.0.1/' package.json && npm publish >/dev/null
  npm view @acme/hello versions --json | grep -q 1.0.1
  npm unpublish @acme/hello@1.0.1
  if npm view @acme/hello versions --json | grep -q 1.0.1; then echo '1.0.1 still published'; exit 1; fi
  npm search acme --parseable | grep -q '^@acme/hello'
  echo published, tagged, unpublished a version, searched
"

say "install it with npm on a clean machine, lodash through the mirror"
in_container "$image" "
  $(steps "$reader")
  mkdir -p /app && cd /app && npm init -y >/dev/null
  npm install @acme/hello
  node -e 'console.log(require(\"@acme/hello\")())' | grep -qx hello-from-pkgyard
  if grep -q '\"resolved\": \"https://registry.npmjs.org' package-lock.json; then echo 'a tarball from npmjs itself'; exit 1; fi
  if npm view @acme/not-here 2>/tmp/out; then echo 'a private scope reached the upstream'; exit 1; fi
  grep -q E404 /tmp/out
  npm audit --audit-level=critical
  echo installed with npm, audited through the registry
"

cached=$(docker compose exec -T postgres psql -U pkgyard -d "$db" -tAc \
  "SELECT count(*) FROM upstream_cache WHERE path LIKE 'tarball/lodash/%' AND status = 200")
[ "$cached" = 1 ] || { echo "the mirror holds $cached lodash tarballs, not 1" >&2; exit 1; }
asked=$(docker compose exec -T postgres psql -U pkgyard -d "$db" -tAc \
  "SELECT count(*) FROM upstream_cache WHERE path LIKE '%@acme/%'")
[ "$asked" = 0 ] || { echo "the upstream was asked for @acme" >&2; exit 1; }

say "install it with yarn classic, yarn itself through the mirror"
in_container "$image" "
  $(steps "$reader")
  mkdir -p /app && cd /app && npm init -y >/dev/null
  npx --yes yarn@1.22.22 add @acme/hello
  node -e 'console.log(require(\"@acme/hello\")())' | grep -qx hello-from-pkgyard
  if grep -q 'registry.npmjs.org' yarn.lock; then echo 'yarn went to npmjs itself'; exit 1; fi
  echo installed with yarn
"

say "ok"
