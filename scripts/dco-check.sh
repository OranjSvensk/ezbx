#!/bin/sh
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

# Developer Certificate of Origin check (see CONTRIBUTING.md).
#
#   scripts/dco-check.sh BASE..HEAD
#
# Every commit in the range, other than merge commits, must carry a
# "Signed-off-by: Name <email>" line whose email is the commit author's
# (letter case ignored), as `git commit -s` adds. Prints each commit that
# lacks one and exits 1; exits 0 when all are signed off.

RANGE="${1:-}"
if [ -z "$RANGE" ]; then
  echo "usage: $0 BASE..HEAD"
  exit 2
fi

commits=$(git rev-list --no-merges "$RANGE") || exit 2
if [ -z "$commits" ]; then
  echo "No commits to check in $RANGE."
  exit 0
fi

fail=0
for c in $commits; do
  email=$(git log -1 --format='%ae' "$c" | tr '[:upper:]' '[:lower:]')
  # The sign-off lines' emails, lower-cased.
  signed=$(git log -1 --format='%B' "$c" | sed -n 's/^Signed-off-by: .*<\([^>]*\)>[[:space:]]*$/\1/p' | tr '[:upper:]' '[:lower:]')
  if ! printf '%s\n' "$signed" | grep -Fqx -- "$email"; then
    # Dependabot authors commits with its noreply address but signs off as support@github.com.
    if [ "$email" = "49699333+dependabot[bot]@users.noreply.github.com" ] && printf '%s\n' "$signed" | grep -Fqx -- "support@github.com"; then
      continue
    fi
    echo "MISSING SIGN-OFF: $(git log -1 --format='%h %s' "$c")"
    fail=1
  fi
done

if [ "$fail" -ne 0 ]; then
  echo ""
  echo "Each commit needs a Signed-off-by line with its author's email (git commit -s)."
  echo "To add one to every commit of your branch: git rebase --signoff BASE, then push with --force-with-lease."
  exit 1
fi
echo "DCO check passed: $(printf '%s\n' "$commits" | wc -l | tr -d ' ') commit(s) signed off."
exit 0
