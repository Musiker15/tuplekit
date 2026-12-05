#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Checks that every commit in BASE..HEAD carries a Signed-off-by line for its author.
# Usage: scripts/check-dco.sh <base-sha> <head-sha>
set -eu
base="$1"
head="$2"
status=0
for sha in $(git rev-list --no-merges "$base..$head"); do
  author="$(git log -1 --format='%an <%ae>' "$sha")"
  if ! git log -1 --format='%B' "$sha" | grep -Fqx "Signed-off-by: $author"; then
    echo "commit $sha has no 'Signed-off-by: $author' line"
    status=1
  fi
done
if [ "$status" -ne 0 ]; then
  echo
  echo "Sign off your commits with: git commit -s (see CONTRIBUTING.md)."
fi
exit $status
