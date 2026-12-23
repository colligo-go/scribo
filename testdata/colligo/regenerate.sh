#!/bin/sh
set -eu
colligo_dir=${1:?usage: regenerate.sh <path to a Colligo checkout>}
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/colligo" "$work/out"
git -C "$colligo_dir" archive HEAD | tar -x -C "$work/colligo"
cp "$here/generate_test.go" "$work/colligo/fetch/scribo_fixture_test.go"
(cd "$work/colligo" && go test -c -o "$work/generate" ./fetch)
SCRIBO_FIXTURE="$work/out" unshare -r -u sh -c "hostname contract-fixture && '$work/generate' -test.run '^TestScriboFixture\$'"
for study in study replaced; do
  sqlite3 "$work/out/$study.db" .dump > "$here/$study.sql"
done
cp -R "$work/out/ena" "$here/"
