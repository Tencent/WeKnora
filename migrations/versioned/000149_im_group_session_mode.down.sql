-- Restoring the narrow constraint fails if any channel still uses group mode;
-- those channels must be switched back explicitly before rollback.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM im_channels WHERE session_mode = 'group') THEN
        RAISE EXCEPTION 'Cannot rollback 000149: im_channels still contains group-mode channels';
    END IF;
END $$;

ALTER TABLE im_channels DROP CONSTRAINT IF EXISTS chk_im_channels_session_mode;
ALTER TABLE im_channels
    ADD CONSTRAINT chk_im_channels_session_mode
    CHECK (session_mode IN ('user', 'thread'));
