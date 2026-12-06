#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
set -e

if ! getent passwd tuplekit >/dev/null; then
  adduser --system --group --home /var/lib/tuplekit --no-create-home \
    --gecos "Tuplekit" --shell /usr/sbin/nologin tuplekit >/dev/null
fi

# The master key encrypts stored database passwords. It is created once and
# never overwritten; back it up separately from /var/lib/tuplekit.
if [ ! -e /etc/tuplekit/master.key ]; then
  umask 077
  head -c 32 /dev/urandom | base64 > /etc/tuplekit/master.key
  chmod 600 /etc/tuplekit/master.key
  chown root:root /etc/tuplekit/master.key
fi
chmod 640 /etc/tuplekit/config.toml
chown root:tuplekit /etc/tuplekit/config.toml

if [ -d /run/systemd/system ]; then
  systemctl daemon-reload >/dev/null || true
  if [ "$1" = "configure" ] && [ -z "$2" ]; then
    echo "Tuplekit installed. Set public_url in /etc/tuplekit/config.toml, then run:"
    echo "  systemctl enable --now tuplekit"
    echo "  journalctl -u tuplekit | grep setup_token"
  else
    systemctl try-restart tuplekit.service >/dev/null || true
  fi
fi
