-- SQLite does not enforce VARCHAR(N) length. Prefixed actors already fit its
-- text affinity; no table rebuild or history copy is necessary. The model's
-- logical capacity is64; retain the existing table, indexes and actor values.
SELECT 1;
