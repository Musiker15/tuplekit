#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Data, configuration and the master key stay unless the package is purged.
set -e
if [ "$1" = "purge" ]; then
  rm -rf /var/lib/tuplekit /etc/tuplekit
  if getent passwd tuplekit >/dev/null; then
    deluser --system tuplekit >/dev/null 2>&1 || true
  fi
fi
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload >/dev/null || true
fi
