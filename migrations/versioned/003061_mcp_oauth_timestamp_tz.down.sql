-- Operator-controlled rollback only; never restore an unknown historic offset.
-- UTC literals preserve the prior reader interpretation. No token is deleted.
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
        IF actual_type = 'timestamp with time zone' THEN
            EXECUTE format('ALTER TABLE %I ALTER COLUMN %I TYPE TIMESTAMP WITHOUT TIME ZONE USING %I AT TIME ZONE %L',
                field.table_name, field.column_name, field.column_name, 'UTC');
        ELSIF actual_type IS DISTINCT FROM 'timestamp without time zone' THEN
            RAISE EXCEPTION 'Unexpected MCP OAuth timestamp type for %.%', field.table_name, field.column_name;
        END IF;
    END LOOP;
END $$;
