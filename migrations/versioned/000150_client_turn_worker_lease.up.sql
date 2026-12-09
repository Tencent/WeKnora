ALTER TABLE messages ADD COLUMN IF NOT EXISTS client_turn_lease_until TIMESTAMPTZ;
