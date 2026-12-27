import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const source = readFileSync(new URL('./IMChannelPanel.vue', import.meta.url), 'utf8')

test('IM channel panel offers a per-chat session mode', () => {
  assert.match(source, /formData\.session_mode === 'chat'/)
  assert.match(source, /formData\.session_mode = 'chat'/)
  assert.match(source, /agentEditor\.im\.sessionModeChat/)
})

test('switching to a platform without thread support preserves chat mode', () => {
  assert.match(
    source,
    /if \(!platformSupportsThread\(p\) && formData\.value\.session_mode === 'thread'\) \{\s*formData\.value\.session_mode = 'user';\s*\}/
  )
})
