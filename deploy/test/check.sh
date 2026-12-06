#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Checks one Tuplekit instance through its reverse proxy.
# Usage: check.sh <base-url> <setup-token>
set -eu
# On Git Bash, curl must see converted paths for the cookie jar.
unset MSYS_NO_PATHCONV
base="$1"
token="$2"
origin="$(printf '%s' "$base" | sed -E 's|^(https?://[^/]+).*|\1|')"
path="$(printf '%s' "$base" | sed -E 's|^https?://[^/]+||')"
jar="$(mktemp)"
fail() { echo "FAIL [$base]: $*"; exit 1; }

curl -skf "$base/healthz" | grep -q ok || fail "healthz"
curl -sk "$base/" | grep -q "<base href=\"$path/\" />" || fail "base href is not $path/"
headers="$(curl -skI "$base/")"
[ "$(printf '%s' "$headers" | grep -ci '^content-security-policy:')" = 1 ] || fail "CSP header missing or duplicated"
printf '%s' "$headers" | grep -qi '^strict-transport-security:' || fail "HSTS missing"
printf '%s' "$headers" | grep -qi "^x-frame-options: DENY" || fail "X-Frame-Options missing"

status="$(curl -sk -o /dev/null -w '%{http_code}' -X POST -H 'Origin: https://evil.example' \
  -H 'Content-Type: application/json' -d '{}' "$base/api/v1/auth/login")"
[ "$status" = 403 ] || fail "cross-site POST got $status, want 403"

body="{\"token\":\"$token\",\"username\":\"owner\",\"display_name\":\"Owner\",\"password\":\"a long test password\"}"
out="$(mktemp)"
status="$(curl -sk -c "$jar" -o "$out" -w '%{http_code}' -X POST -H "Origin: $origin" \
  -H 'Content-Type: application/json' -d "$body" "$base/api/v1/setup")" || fail "setup request failed"
[ "$status" = 201 ] || fail "setup got $status, want 201: $(cat "$out")"
rm -f "$out"
grep -q '__Host-tuplekit_session' "$jar" || fail "no session cookie"
session="$(curl -sk -b "$jar" "$base/api/v1/session")" || fail "session request failed"
printf '%s' "$session" | grep -q '"authenticated":true' || fail "session not authenticated: $session"
printf '%s' "$session" | grep -q '"state":"mfa_setup_required"' || fail "owner must set up a second factor: $session"
rm -f "$jar"
echo "ok   $base"
