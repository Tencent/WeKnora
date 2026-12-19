-- No-op down migration: UTC canonicalization preserves the exact instant in time
-- and original per-row local timezone offsets are intentionally not restored.
SELECT 1;
