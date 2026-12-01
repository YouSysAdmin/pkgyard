#!/bin/sh
#
# Lets the replica of the replica profile stream from this server. Runs
# on first init only.
set -e
echo "host replication pkgyard all scram-sha-256" >>"$PGDATA/pg_hba.conf"
