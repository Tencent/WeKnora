CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_messages_client_turn_role
ON messages (session_id, request_id, role)
WHERE deleted_at IS NULL AND request_id LIKE 'miko-turn-%';
