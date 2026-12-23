#!/usr/bin/env bash
# Run from a checkout with Go and Docker. Never connect to an existing database.
set -euo pipefail
cd "$(dirname "$0")/.."
password="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
pg="$(docker run --rm -d -p 127.0.0.1::5432 -e POSTGRES_PASSWORD="$password" paradedb/paradedb:v0.25.11-pg17)"
trap 'docker rm -fv "$pg" >/dev/null' EXIT
for _ in {1..90}; do
    if docker exec "$pg" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; then break; fi
    sleep 1
done
port="$(docker port "$pg" 5432/tcp | cut -d: -f2)"
dsn="host=127.0.0.1 port=$port user=postgres password=$password sslmode=disable"
psql=(docker exec -i "$pg" psql -X -v ON_ERROR_STOP=1 -U postgres)
"${psql[@]}" -c 'CREATE DATABASE migration_test'
for db in migration_test postgres; do
    "${psql[@]}" -d "$db" <<'SQL'
CREATE TABLE knowledges (id varchar(36) PRIMARY KEY, tenant_id integer NOT NULL,
    knowledge_base_id text, metadata json, deleted_at timestamptz, folder_path text NOT NULL DEFAULT '');
CREATE TABLE users (id varchar(36) PRIMARY KEY);
INSERT INTO knowledges (id,tenant_id) VALUES ('doc-a',1),('doc-b',2);
INSERT INTO users (id) VALUES ('user-a');
SQL
done

# Migration tests deliberately alter the version ledger. Keep their database separate.
migrations="$PWD/extensions/document-acl/migrations"
WEKNORA_ACL_TEST_DSN="$dsn dbname=migration_test" WEKNORA_ACL_MIGRATION_DIR="$migrations" \
    go test -count=1 ./internal/documentacl/migration
for file in "$migrations"/*.up.sql; do
    "${psql[@]}" -d postgres < "$file"
done
"${psql[@]}" -d postgres -c 'CREATE EXTENSION IF NOT EXISTS vector; CREATE EXTENSION IF NOT EXISTS pg_search'
WEKNORA_ACL_TEST_DSN="$dsn dbname=postgres" WEKNORA_ACL_PRODUCTION_HOOK_TEST=1 \
    go test -count=1 -p 1 ./internal/documentacl/{policy,principal,store,service,retrieval,native}
