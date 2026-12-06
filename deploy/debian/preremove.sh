#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
set -e
if [ -d /run/systemd/system ] && [ "$1" = "remove" ]; then
  systemctl stop tuplekit.service >/dev/null 2>&1 || true
  systemctl disable tuplekit.service >/dev/null 2>&1 || true
fi
