#!/usr/bin/env bash
set -euo pipefail
trap 'for p in .pending-cache third_party/anydoc-go/target third_party/anydoc-go/patched-anydoc; do if [ -d "$p" ]; then chmod -R a+rX "$p"; fi; done' EXIT
export CARGO_BUILD_JOBS=2
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y --no-install-recommends build-essential libsqlite3-dev ca-certificates curl git pkg-config >evidence/build-packages.txt
curl --proto '=https' --tlsv1.2 -fsSL https://sh.rustup.rs -o /tmp/rustup-init.sh
bash /tmp/rustup-init.sh -y --profile minimal --default-toolchain 1.99.1 --no-modify-path
export PATH="$CARGO_HOME/bin:$PATH"
git config --global --add safe.directory /src
bash scripts/build-anydoc-lib.sh 2>&1 | tee evidence/native-build.log
export JIEBA_DICT_DIR="$GOMODCACHE/github.com/yanyiwu/gojieba@v1.4.7/deps/cppjieba/dict"
go test -tags anydoc,sqlite_fts5 ./internal/application/service ./internal/application/repository ./internal/types \
  -run 'TestPendingOffice|TestExactPersonal|TestExactStandalone|TestExactWorkbook|TestPersonalRecoveryExact|TestPersonalRecoveryPreflight|TestPersonalCatalogEncrypted' \
  -count=1 -timeout=18m -v 2>&1 | tee evidence/regression.log
go test -race -tags anydoc,sqlite_fts5 ./internal/application/service \
  -run 'TestPendingOffice|TestPersonalRecoveryPreflight|TestPersonalRecoveryExactExecution' \
  -count=1 -timeout=12m -v 2>&1 | tee evidence/race.log
go test -c -ldflags='-w -s' -tags anydoc,sqlite_fts5 -o artifacts/pending-office-tests ./internal/application/service
[[ "$SOURCE_SHA" =~ ^[0-9a-f]{40}$ ]]
COMMIT_ID="$SOURCE_SHA" BUILD_TIME="$(date -u +%FT%TZ)" GO_VERSION="$(go version)" make build-prod GO_BUILD_TAGS=anydoc
mv WeKnora artifacts/WeKnora
go version -m artifacts/WeKnora >evidence/build-info.txt
grep -F "handler.CommitID=$SOURCE_SHA" evidence/build-info.txt >/dev/null
sha256sum artifacts/* >evidence/binaries.sha256
cp evidence/source-sha.txt artifacts/source-sha.txt
