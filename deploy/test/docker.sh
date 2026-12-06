#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Runs the Tuplekit image behind nginx and Apache2, each on its own
# subdomain-style host and under the sub path /db, using the example
# configurations from deploy/ with only addresses and certificates replaced.
# Usage: deploy/test/docker.sh [image]   (default: builds tuplekit:test)
set -eu
cd "$(dirname "$0")/../.."
# Git Bash on Windows: pass paths to docker.exe unchanged, in Windows form.
export MSYS_NO_PATHCONV=1
hostpath() { if command -v cygpath >/dev/null 2>&1; then cygpath -w "$1"; else printf '%s' "$1"; fi; }
image="${1:-}"
if [ -z "$image" ]; then
  image=tuplekit:test
  docker build -q -t "$image" . >/dev/null
fi
docker build -q -t tuplekit-test-apache -f deploy/test/apache.Dockerfile deploy/test >/dev/null

work="$(mktemp -d)"
net=tuplekit-proxytest
cleanup() {
  docker rm -f tk-nginx-root tk-nginx-sub tk-apache-root tk-apache-sub px-nginx px-apache >/dev/null 2>&1 || true
  docker network rm "$net" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
cleanup
work="$(mktemp -d)"
mkdir -p "$work/certs" "$work/nginx" "$work/apache"
docker network create "$net" >/dev/null

docker run --rm -v "$(hostpath "$work/certs"):/c" alpine:3 sh -c \
  "apk add -q openssl && openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=localhost -keyout /c/key.pem -out /c/cert.pem 2>/dev/null && chmod 644 /c/*.pem"

start_app() { # name public_url
  docker run -d --name "$1" --network "$net" \
    -e TUPLEKIT_PUBLIC_URL="$2" \
    -e TUPLEKIT_TRUSTED_PROXIES="10.0.0.0/8,172.16.0.0/12,192.168.0.0/16" \
    -e TUPLEKIT_MASTER_KEY="$(head -c 32 /dev/urandom | base64)" \
    --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges:true \
    "$image" >/dev/null
}
start_app tk-nginx-root https://localhost:8443
start_app tk-nginx-sub https://localhost:8444/db
start_app tk-apache-root https://localhost:8445
start_app tk-apache-sub https://localhost:8446/db

# nginx: the example files with the upstream, host name and certificate swapped.
sed -e 's|127.0.0.1:8080|tk-nginx-root:8080|' -e 's|db.example.com|localhost|' \
    -e 's|/etc/letsencrypt/live/localhost/fullchain.pem|/certs/cert.pem|' \
    -e 's|/etc/letsencrypt/live/localhost/privkey.pem|/certs/key.pem|' \
    deploy/nginx/tuplekit-subdomain.conf > "$work/nginx/root.conf"
{
  echo "server {"
  echo "  listen 8444 ssl; server_name localhost;"
  echo "  ssl_certificate /certs/cert.pem; ssl_certificate_key /certs/key.pem;"
  sed -e 's|127.0.0.1:8080|tk-nginx-sub:8080|' deploy/nginx/tuplekit-subpath.conf
  echo "}"
} > "$work/nginx/sub.conf"
sed -i 's|listen 443 ssl;|listen 8443 ssl;|; s|listen \[::\]:443 ssl;||' "$work/nginx/root.conf"
docker run -d --name px-nginx --network "$net" -p 127.0.0.1:8443:8443 -p 127.0.0.1:8444:8444 \
  -v "$(hostpath "$work/nginx"):/etc/nginx/conf.d:ro" -v "$(hostpath "$work/certs"):/certs:ro" nginx:stable >/dev/null

# Apache2 from Debian 13 with the example files.
sed -e 's|127.0.0.1:8080|tk-apache-root:8080|' -e 's|ServerName db.example.com|ServerName localhost|' \
    -e 's|/etc/letsencrypt/live/db.example.com/fullchain.pem|/certs/cert.pem|' \
    -e 's|/etc/letsencrypt/live/db.example.com/privkey.pem|/certs/key.pem|' \
    -e 's|<VirtualHost \*:443>|<VirtualHost *:8445>|' \
    deploy/apache2/tuplekit-subdomain.conf > "$work/apache/root.conf"
{
  echo "<VirtualHost *:8446>"
  echo "  ServerName localhost"
  echo "  SSLEngine on"
  echo "  SSLCertificateFile /certs/cert.pem"
  echo "  SSLCertificateKeyFile /certs/key.pem"
  sed -e 's|127.0.0.1:8080|tk-apache-sub:8080|' deploy/apache2/tuplekit-subpath.conf
  echo "</VirtualHost>"
} > "$work/apache/sub.conf"
printf 'Listen 8445\nListen 8446\n' > "$work/apache/ports.conf"
docker run -d --name px-apache --network "$net" -p 127.0.0.1:8445:8445 -p 127.0.0.1:8446:8446 \
  -v "$(hostpath "$work/apache"):/etc/apache2/sites-enabled:ro" -v "$(hostpath "$work/certs"):/certs:ro" tuplekit-test-apache >/dev/null

token_of() {
  for _ in $(seq 1 30); do
    t="$(docker logs "$1" 2>&1 | sed -n 's/.*setup_token=\([A-Za-z0-9_-]*\).*/\1/p' | tail -1)"
    [ -n "$t" ] && { echo "$t"; return; }
    sleep 1
  done
  echo "no setup token from $1" >&2; docker logs "$1" >&2; exit 1
}
for _ in $(seq 1 30); do
  curl -skf https://localhost:8443/healthz >/dev/null 2>&1 && curl -skf https://localhost:8446/db/healthz >/dev/null 2>&1 && break
  sleep 1
done

sh ${CHECK_TRACE:+-x} deploy/test/check.sh https://localhost:8443 "$(token_of tk-nginx-root)"
sh ${CHECK_TRACE:+-x} deploy/test/check.sh https://localhost:8444/db "$(token_of tk-nginx-sub)"
sh ${CHECK_TRACE:+-x} deploy/test/check.sh https://localhost:8445 "$(token_of tk-apache-root)"
sh ${CHECK_TRACE:+-x} deploy/test/check.sh https://localhost:8446/db "$(token_of tk-apache-sub)"
for c in tk-nginx-root tk-nginx-sub tk-apache-root tk-apache-sub; do
  [ "$(docker inspect -f '{{.State.Health.Status}}' "$c")" != unhealthy ] || { echo "FAIL: $c is unhealthy"; exit 1; }
done
echo "Docker image works behind nginx and Apache2, on a subdomain and under /db."
