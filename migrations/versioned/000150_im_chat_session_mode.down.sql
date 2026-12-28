-- Migration: 000150_im_chat_session_mode
-- Description: Restore the user/thread IM session mode constraint
UPDATE im_channels SET session_mode = 'user' WHERE session_mode = 'chat';

ALTER TABLE im_channels DROP CONSTRAINT IF EXISTS chk_im_channels_session_mode;
ALTER TABLE im_channels
    ADD CONSTRAINT chk_im_channels_session_mode
    CHECK (session_mode IN ('user', 'thread'));

COMMENT ON COLUMN im_channels.session_mode IS
    'Session resolution mode: user (per user+chat, default) or thread (per thread)';
