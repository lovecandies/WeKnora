-- Migration: 000149_im_channel_require_mention
-- Description: Add channel-level group @mention gate for IM channels

ALTER TABLE im_channels
    ADD COLUMN IF NOT EXISTS require_mention BOOLEAN NOT NULL DEFAULT TRUE;

COMMENT ON COLUMN im_channels.require_mention IS
    'Require an explicit @mention in group chats before replying (default true)';
