-- A private singleton, separate from operator-readable system settings.
-- Redis workers provision it only if no signing key is configured.
CREATE TABLE asynq_signing_key (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    secret BYTEA NOT NULL CHECK (octet_length(secret) = 32)
);
