#!/bin/sh
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

# Self-test for scripts/dco-check.sh. Builds a throwaway repository with
# commits that must pass and fail, and checks the script's answer for each.
#
#   sh scripts/dco-check-test.sh

CHECKER="$(cd "$(dirname "$0")" && pwd)/dco-check.sh"
WORK=$(mktemp -d) || exit 2
trap 'rm -rf "$WORK"' EXIT
failures=0
AT='@'

cd "$WORK" || exit 2
git init -q && git config user.name Test && git config user.email "test${AT}example.com"
git config commit.gpgsign false
echo base > f && git add f && git commit -qm base
BASE=$(git rev-parse HEAD)

# expect passes|fails DESCRIPTION. A pass must have checked a commit,
# except in the one case that has none.
expect() {
  out=$(sh "$CHECKER" "$BASE..HEAD" 2>&1)
  code=$?
  checked=yes
  case "$out" in *"No commits to check"*) checked=no ;; esac
  if [ "$2" = "no commits in the range" ]; then checked=yes; fi
  if { [ "$1" = passes ] && [ "$code" -eq 0 ] && [ "$checked" = yes ]; } || { [ "$1" = fails ] && [ "$code" -eq 1 ]; }; then
    echo "ok    $2"
  else
    echo "FAIL  $2 (wanted $1, exit $code)"
    printf '%s\n' "$out" | sed 's/^/      /'
    failures=$((failures + 1))
  fi
  git reset -q --hard "$BASE"
}

# commit LINE GIT-COMMIT-ARGS...: adds LINE to a file and commits it.
commit() { echo "$1" >> f && git add f && shift && git commit -q "$@"; }

expect passes "no commits in the range"

commit a -s -m "signed with git commit -s"
expect passes "signed-off commit"

commit a -m "plain commit"
expect fails "commit without a sign-off"

commit a -s -m one; commit b -m two
expect fails "one of two commits unsigned"

commit a -m "other person" -m "Signed-off-by: Someone Else <someone${AT}example.org>"
expect fails "sign-off by someone other than the author"

commit a -m "case" -m "Signed-off-by: Test <TEST${AT}Example.COM>"
expect passes "sign-off email in another letter case"

commit a -m "trailing space" -m "Signed-off-by: Test <test${AT}example.com>  "
expect passes "sign-off with trailing spaces"

commit a -m "mentioned only" -m "Please add Signed-off-by: Test <test${AT}example.com> next time"
expect fails "sign-off text not on its own line"

git checkout -q -b side
echo side > g && git add g && git commit -q -s -m side
git checkout -q -
commit a -s -m main
git merge -q --no-ff --no-edit side
if [ "$(git rev-list --merges "$BASE..HEAD" | wc -l)" -ne 1 ]; then
  echo "FAIL  the merge case made no merge commit"
  failures=$((failures + 1))
fi
expect passes "merge commit itself needs no sign-off"

echo ""
if [ "$failures" -ne 0 ]; then
  echo "$failures case(s) failed."
  exit 1
fi
echo "All DCO checker cases passed."
