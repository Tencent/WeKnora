-- Keep the SQLite schema aligned with the PostgreSQL baseline. SQLite deployments
-- never bind a dedicated chunk store, so every workspace is terminal primary;
-- schema parity is asserted by tests.
ALTER TABLE tenants ADD COLUMN chunk_store_config TEXT;
ALTER TABLE tenants ADD COLUMN data_store_mode TEXT;
UPDATE tenants SET data_store_mode = 'primary' WHERE data_store_mode IS NULL;
