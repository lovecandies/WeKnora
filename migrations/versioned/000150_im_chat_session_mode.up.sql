-- Migration: 000150_im_chat_session_mode
-- Description: Allow per-chat session mode for IM channels
DO $$ BEGIN RAISE NOTICE '[Migration 000150] Expanding IM session_mode constraint'; END $$;

ALTER TABLE im_channels DROP CONSTRAINT IF EXISTS chk_im_channels_session_mode;
ALTER TABLE im_channels
    ADD CONSTRAINT chk_im_channels_session_mode
    CHECK (session_mode IN ('user', 'thread', 'chat'));

COMMENT ON COLUMN im_channels.session_mode IS
    'Session resolution mode: user (per user+chat, default), thread (per thread), or chat (per chat)';

DO $$ BEGIN RAISE NOTICE '[Migration 000150] IM chat session mode enabled'; END $$;
