#!/bin/sh
set -eu
colligo_dir=${1:?usage: regenerate.sh <path to a Colligo checkout>}
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
GOTOOLCHAIN=go$(sed -n 's/^go //p' "$here/../../go.mod")
export GOTOOLCHAIN
mkdir "$work/colligo" "$work/out"
git -C "$colligo_dir" archive HEAD | tar -x -C "$work/colligo"
cp "$here/generate_test.go" "$work/colligo/internal/fetch/scribo_fixture_test.go"
(cd "$work/colligo" && go test -c -o "$work/generate" ./internal/fetch)
SCRIBO_FIXTURE="$work/out" unshare -r -u sh -c "hostname contract-fixture && '$work/generate' -test.run '^TestScriboFixture\$'"
sqlite3 "$work/out/restricted.db" \
  "UPDATE study_meta SET value = x'000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f' WHERE key = 'salt'"
for study in study replaced restricted; do
  sqlite3 "$work/out/$study.db" .dump > "$here/$study.sql"
done
cp -R "$work/out/ena" "$work/out/clinic" "$here/"
