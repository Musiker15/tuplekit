#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Runs inside a Debian 13 container: installs the .deb, checks what the
# package set up, then serves Tuplekit behind Apache2 (under /db) and behind
# nginx (own host name), using the example files the package ships.
# Usage: deploy/test/native.sh <path-to-amd64.deb>
set -eu
deb="$1"
here="$(cd "$(dirname "$0")" && pwd)"
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq --no-install-recommends apache2 nginx ssl-cert curl systemd ca-certificates >/dev/null
dpkg -i "$deb" >/dev/null

fail() { echo "FAIL: $*"; exit 1; }
getent passwd tuplekit >/dev/null || fail "system user tuplekit missing"
[ "$(stat -c '%a %U' /etc/tuplekit/master.key)" = "600 root" ] || fail "master key must be 0600 root"
[ "$(stat -c '%a %U:%G' /etc/tuplekit/config.toml)" = "640 root:tuplekit" ] || fail "config must be 0640 root:tuplekit"
runuser -u tuplekit -- cat /etc/tuplekit/master.key >/dev/null 2>&1 && fail "the service user must not read the master key"
systemd-analyze verify /usr/lib/systemd/system/tuplekit.service || fail "systemd unit does not verify"
echo "ok   package: user, files, permissions and systemd unit"

# Prints the setup token from a log file, or nothing.
token_from() {
  sed -n 's/.*setup_token=\([A-Za-z0-9_-]*\).*/\1/p' "$1" | tail -1
}

# Waits until the instance answers through the proxy and prints its token.
wait_for() { # log url
  for _ in $(seq 1 30); do
    t="$(token_from "$1")"
    if [ -n "$t" ] && curl -skf "$2/healthz" >/dev/null 2>&1; then
      echo "$t"
      return
    fi
    sleep 1
  done
  cat "$1" >&2
  fail "no answer from $2"
}

# Without a running systemd, do what the unit does: create the state
# directory and pass the master key as a credential.
install -d -o tuplekit -g tuplekit -m 0700 /var/lib/tuplekit
install -d -o tuplekit -g tuplekit -m 0700 /run/tuplekit-creds
install -o tuplekit -m 0400 /etc/tuplekit/master.key /run/tuplekit-creds/master-key
sed -i 's|^public_url = .*|public_url = "https://localhost/db"|' /etc/tuplekit/config.toml
runuser -u tuplekit -- env CREDENTIALS_DIRECTORY=/run/tuplekit-creds \
  tuplekit serve -config /etc/tuplekit/config.toml >/tmp/tuplekit.log 2>&1 &

# Apache2 with the packaged sub path example inside the default TLS site.
a2enmod -q ssl proxy proxy_http headers
a2ensite -q default-ssl
conf=/etc/apache2/sites-available/default-ssl.conf
example=/usr/share/doc/tuplekit/examples/apache2/tuplekit-subpath.conf
awk -v ex="$example" '/<\/VirtualHost>/ { while ((getline line < ex) > 0) print line } { print }' "$conf" > "$conf.new"
mv "$conf.new" "$conf"
apachectl configtest
apachectl start

sh "$here/check.sh" https://localhost/db "$(wait_for /tmp/tuplekit.log https://localhost/db)"
runuser -u tuplekit -- env CREDENTIALS_DIRECTORY=/run/tuplekit-creds tuplekit doctor -config /etc/tuplekit/config.toml

# A second instance behind nginx with the packaged subdomain example, on
# ports 8443 and 8088 because Apache2 and the first instance use the others.
install -d -o tuplekit -g tuplekit -m 0700 /var/lib/tuplekit-nginx
runuser -u tuplekit -- env CREDENTIALS_DIRECTORY=/run/tuplekit-creds TUPLEKIT_LISTEN=127.0.0.1:8081 \
  TUPLEKIT_PUBLIC_URL=https://localhost:8443 TUPLEKIT_DATA_DIR=/var/lib/tuplekit-nginx \
  tuplekit serve -config /etc/tuplekit/config.toml >/tmp/tuplekit-nginx.log 2>&1 &
rm -f /etc/nginx/sites-enabled/default
sed -e 's|127.0.0.1:8080|127.0.0.1:8081|' \
    -e 's|server_name db.example.com;|server_name localhost;|' \
    -e 's|listen 443 ssl;|listen 8443 ssl;|' -e 's|listen \[::\]:443 ssl;||' \
    -e 's|listen 80;|listen 8088;|' -e 's|listen \[::\]:80;||' \
    -e 's|/etc/letsencrypt/live/db.example.com/fullchain.pem|/etc/ssl/certs/ssl-cert-snakeoil.pem|' \
    -e 's|/etc/letsencrypt/live/db.example.com/privkey.pem|/etc/ssl/private/ssl-cert-snakeoil.key|' \
    /usr/share/doc/tuplekit/examples/nginx/tuplekit-subdomain.conf > /etc/nginx/sites-enabled/tuplekit.conf
nginx -t
nginx

sh "$here/check.sh" https://localhost:8443 "$(wait_for /tmp/tuplekit-nginx.log https://localhost:8443)"
echo "The .deb works natively on Debian 13 behind Apache2 (under /db) and nginx (own host name)."
