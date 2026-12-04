#!/usr/bin/env bash
# Shared helpers for WeKnora git hooks (mirrors .github/workflows and PR checklist).

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

hook_skip() {
  [[ "${SKIP_HOOKS:-}" == "1" ]]
}

# Git invokes hooks with stdin reserved for hook input. On Windows, stdout may
# be a closed pipe; a failed printf under `set -e` aborts the hook even though
# the check itself passed. Logs are diagnostics only, so send them to stderr
# and never let a closed log stream fail the hook.
log_step() {
  printf '→ %s\n' "$*" >&2 || true
}

log_ok() {
  printf '✓ %s\n' "$*" >&2 || true
}

log_fail() {
  printf '✗ %s\n' "$*" >&2 || true
}

# File types we expect hand-edited in PRs (skip sample-data / generated blobs).
WHITESPACE_PATHSPECS=(
  '*.go'
  '*.ts' '*.tsx' '*.vue' '*.js' '*.mjs'
  '*.yaml' '*.yml' '*.json'
  '*.sh' '*.sql'
  'Makefile'
  'frontend/package.json'
  'frontend/package-lock.json'
)

# Best-effort fetch so merge-base matches CI (origin/main).
ensure_origin_main() {
  git -C "$ROOT" fetch origin main --quiet 2>/dev/null || true
}

merge_base() {
  ensure_origin_main
  local base
  base="$(git -C "$ROOT" merge-base HEAD origin/main 2>/dev/null || true)"
  if [[ -n "$base" ]]; then
    printf '%s\n' "$base"
    return
  fi
  base="$(git -C "$ROOT" merge-base HEAD main 2>/dev/null || true)"
  if [[ -n "$base" ]]; then
    printf '%s\n' "$base"
    return
  fi
  git -C "$ROOT" rev-parse HEAD~1
}

# Prefer the open PR's base SHA (matches GitHub CI diff) when gh is available.
pr_diff_base_ref() {
  ensure_origin_main
  if command -v gh >/dev/null 2>&1; then
    local base_sha
    base_sha="$(gh pr view --json baseRefOid --jq .baseRefOid 2>/dev/null || true)"
    if [[ -n "$base_sha" && "$base_sha" != "null" ]]; then
      printf '%s\n' "$base_sha"
      return
    fi
  fi
  if git -C "$ROOT" rev-parse --verify origin/main >/dev/null 2>&1; then
    printf '%s\n' "origin/main"
    return
  fi
  printf '%s\n' "main"
}

check_whitespace() {
  log_step "git diff --check (source files)"
  if [[ "${1:-}" == "--cached" ]]; then
    if git -C "$ROOT" diff --cached --quiet -- "${WHITESPACE_PATHSPECS[@]}"; then
      log_ok "no staged source changes to check"
      return 0
    fi
    git -C "$ROOT" diff --check --cached -- "${WHITESPACE_PATHSPECS[@]}"
  else
    if git -C "$ROOT" diff --quiet "$@" -- "${WHITESPACE_PATHSPECS[@]}"; then
      log_ok "no changed source files to check"
      return 0
    fi
    git -C "$ROOT" diff --check "$@" -- "${WHITESPACE_PATHSPECS[@]}"
  fi
  log_ok "no whitespace errors"
}

check_gofmt_files() {
  local mode="$1" # check | write
  shift
  local -a files=("$@")
  if [[ ${#files[@]} -gt 0 ]]; then
    local -a existing=()
    local f rel
    for f in "${files[@]}"; do
      if [[ -f "$f" ]]; then
        existing+=("$f")
        continue
      fi
      rel="${f#"$ROOT"/}"
      if [[ -f "$ROOT/$rel" ]]; then
        existing+=("$ROOT/$rel")
      fi
    done
    files=("${existing[@]}")
  fi
  [[ ${#files[@]} -gt 0 ]] || return 0

  local unformatted
  if [[ "$mode" == "write" ]]; then
    log_step "gofmt (auto-format staged Go files)"
    gofmt -w "${files[@]}"
    # Re-stage formatted files.
    git -C "$ROOT" add -- "${files[@]}"
    log_ok "gofmt applied"
    return 0
  fi

  log_step "gofmt (check)"
  unformatted="$(gofmt -l "${files[@]}")"
  if [[ -n "$unformatted" ]]; then
    log_fail "the following Go files are not gofmt-formatted:"
    printf '%s\n' "$unformatted" >&2
    log_fail "run: gofmt -w <files>  (or commit again after pre-commit auto-format)"
    return 1
  fi
  log_ok "gofmt"
}

run_golangci_if_available() {
  local from_rev="$1"
  if ! command -v golangci-lint >/dev/null 2>&1; then
    log_step "golangci-lint not installed; skip (install: https://golangci-lint.run)"
    return 0
  fi
  log_step "golangci-lint run --new-from-rev=$from_rev ./..."
  (
    cd "$ROOT"
    golangci-lint run --new-from-rev="$from_rev" ./...
  )
  log_ok "golangci-lint"
}

# Windows developers usually have no gcc, so CGO is disabled and the
# duckdb/sqlite-vec bindings cannot compile at all. Run the same checks in the
# Linux Go container instead of skipping them; CI (app.yml) remains the
# authority and uses the identical package set.
windows_without_cgo() {
  [[ "$(go env GOOS 2>/dev/null)" == "windows" && "$(go env CGO_ENABLED 2>/dev/null)" == "0" ]]
}

docker_go() {
  # Do not pass -w: Git Bash rewrites the container path (/src) into a Windows
  # path. cd inside the script instead. The volume source must also be an
  # explicit Windows path, otherwise Git Bash passes /f/... and Docker mounts
  # an empty directory.
  local host_root
  host_root="$(cygpath -m "$ROOT" 2>/dev/null || printf '%s' "$ROOT")"
  # --mount avoids MSYS path rewriting of both source and target; -v would turn
  # the container target /src into C:/Program Files/Git/src under Git Bash.
  MSYS_NO_PATHCONV=1 docker run --rm \
    --mount "type=bind,source=$host_root,target=/src" \
    --mount "type=volume,source=weknora-gomod,target=/go/pkg/mod" \
    -e GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" \
    -e GOSUMDB=off \
    golang:1.26 bash -c "cd /src && $1"
}

run_app_vet_test() {
  if windows_without_cgo; then
    log_step "windows without CGO: go vet/test in golang:1.26 container (CI parity)"
    docker_go '
      apt-get update -qq && apt-get install -y -qq libsqlite3-dev >/dev/null &&
      mapfile -t all_pkgs < <(go list ./... | grep -v "/docreader/") &&
      go vet -tags sqlite_fts5 "${all_pkgs[@]}" &&
      mapfile -t pkgs < <(printf "%s\n" "${all_pkgs[@]}" | grep -Ev "/internal/(stream|sandbox|agent|im)(/|$)|/tests/lite_smoke$") &&
      WEKNORA_LOG_FORMAT="" go test -tags sqlite_fts5 -count=1 "${pkgs[@]}" &&
      go build ./cmd/server
    '
    log_ok "go vet/test (container)"
    return 0
  fi
  # Use the same application package set as CI, including callers of changed
  # packages. Testing only directly changed packages misses contract regressions.
  (
    cd "$ROOT"
    local package_list
    package_list="$(go list ./...)"
    local -a pkgs=()
    while IFS= read -r line; do
      [[ -z "$line" || "$line" == *"/docreader/"* ]] && continue
      pkgs+=("$line")
    done <<< "$package_list"
    if [[ ${#pkgs[@]} -eq 0 ]]; then
      log_fail "no application packages found"
      exit 1
    fi
    log_step "go vet -tags sqlite_fts5 (all app packages, like CI)"
    go vet -tags sqlite_fts5 "${pkgs[@]}"
    log_ok "go vet"
    run_go_test_packages "${pkgs[@]}"
  )
}

run_server_build() {
  if windows_without_cgo; then
    # Covered by run_app_vet_test's container step, which installs libsqlite3-dev
    # once; a second container would need the same apt install.
    log_ok "go build ./cmd/server (covered by container step)"
    return 0
  fi
  ( cd "$ROOT" && go build ./cmd/server )
}

run_go_test_packages() {
  local -a pkgs=("$@")
  if [[ ${#pkgs[@]} -eq 0 ]]; then
    log_step "no Go packages; skip go test"
    return 0
  fi
  log_step "go test -tags sqlite_fts5 (${#pkgs[@]} app package(s), like CI)"
  (
    cd "$ROOT"
    # Match app.yml: a developer's custom log template must not alter assertions.
    WEKNORA_LOG_FORMAT="" go test -tags sqlite_fts5 -count=1 "${pkgs[@]}"
  )
  log_ok "go test"
}

run_client_checks() {
  log_step "client: gofmt, go vet && go test -race"
  (
    cd "$ROOT/client"
    local unformatted
    unformatted="$(gofmt -l .)"
    if [[ -n "$unformatted" ]]; then
      log_fail "the following client Go files are not gofmt-formatted:"
      printf '%s\n' "$unformatted" >&2
      return 1
    fi
    go vet ./...
    WEKNORA_LOG_FORMAT="" go test -race -count=1 ./...
  )
  log_ok "client checks"
}

run_cli_checks() {
  run_client_checks
  log_step "cli: go vet && go test"
  (
    cd "$ROOT/cli"
    go vet ./...
    WEKNORA_LOG_FORMAT="" go test -count=1 ./...
  )
  log_ok "cli checks"
}

run_frontend_checks() {
  log_step "frontend: verify (test, type-check, build)"
  "$ROOT/scripts/verify_frontend_pr.sh"
  log_ok "frontend checks"
}

paths_match_prefix() {
  local prefix="$1"
  shift
  local p
  for p in "$@"; do
    [[ "$p" == "$prefix"* ]] && return 0
  done
  return 1
}
