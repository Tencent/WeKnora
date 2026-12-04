-- Adapt upstream #4207 without reusing its conflicting migration number.
-- Existing naive literals were read as UTC. Preserve that interpretation:
-- their original writer zone is unknown, so no historic offset is guessed.
-- Refresh leases already use timestamptz and are deliberately untouched.
-- A deployment may already have timestamptz columns. Do not reinterpret them
-- again through the session's zone, including after an unknown DDL outcome.
DO $$
DECLARE field RECORD; actual_type TEXT;
BEGIN
    FOR field IN SELECT * FROM (VALUES
        ('mcp_oauth_tokens', 'expires_at'),
        ('mcp_oauth_tokens', 'created_at'),
        ('mcp_oauth_tokens', 'updated_at'),
        ('mcp_oauth_clients', 'created_at'),
        ('mcp_oauth_clients', 'updated_at')
    ) AS columns_to_convert(table_name, column_name)
    LOOP
        SELECT a.atttypid::regtype::text INTO actual_type
        FROM pg_attribute a
        WHERE a.attrelid = to_regclass(format('%I', field.table_name))
          AND a.attname = field.column_name AND NOT a.attisdropped;
        IF actual_type = 'timestamp without time zone' THEN
            EXECUTE format('ALTER TABLE %I ALTER COLUMN %I TYPE TIMESTAMP WITH TIME ZONE USING %I AT TIME ZONE %L',
                field.table_name, field.column_name, field.column_name, 'UTC');
        ELSIF actual_type IS DISTINCT FROM 'timestamp with time zone' THEN
            RAISE EXCEPTION 'Unexpected MCP OAuth timestamp type for %.%', field.table_name, field.column_name;
        END IF;
    END LOOP;
END $$;
