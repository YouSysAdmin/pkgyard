#!/bin/sh
# Runs after pkgyard-server lands. The account comes from its sysusers file, the server is not started: it needs a
# database and its secrets first. An upgrade restarts a running server into the new binary.
set -e
systemd-sysusers pkgyard-server.conf >/dev/null 2>&1 || systemd-sysusers >/dev/null 2>&1 || true
# A system without systemd-sysusers gets the same account by useradd.
if ! id pkgyard >/dev/null 2>&1 && command -v useradd >/dev/null 2>&1; then
  useradd --system --home-dir /var/lib/pkgyard --no-create-home --shell /usr/sbin/nologin \
    --comment "pkgyard server" pkgyard >/dev/null 2>&1 || true
fi
if id pkgyard >/dev/null 2>&1; then
  mkdir -p /var/lib/pkgyard
  chown pkgyard:pkgyard /var/lib/pkgyard
  chmod 750 /var/lib/pkgyard
  chgrp pkgyard /etc/pkgyard/pkgyard.yaml /etc/pkgyard/server.env 2>/dev/null || true
fi
systemctl daemon-reload >/dev/null 2>&1 || true
systemctl try-restart --no-block pkgyard-server >/dev/null 2>&1 || true
if ! systemctl is-enabled pkgyard-server >/dev/null 2>&1; then
  cat <<'MSG'
pkgyard-server is installed. Before starting it:

  1. Set the database, the two secrets and the first administrator in
     /etc/pkgyard/server.env
  2. Set server.public_url in /etc/pkgyard/pkgyard.yaml
  3. systemctl enable --now pkgyard-server
MSG
fi
