-- Allow group-based IM session mode so all members of a chat share one
-- conversation context. Migration 000028 originally restricted session_mode to
-- ('user', 'thread'); widen the CHECK to include 'group'.
ALTER TABLE im_channels DROP CONSTRAINT IF EXISTS chk_im_channels_session_mode;
ALTER TABLE im_channels
    ADD CONSTRAINT chk_im_channels_session_mode
    CHECK (session_mode IN ('user', 'thread', 'group'));
