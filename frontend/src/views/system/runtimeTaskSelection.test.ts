import assert from 'node:assert/strict'
import test from 'node:test'

import type { RuntimeTask } from '@/api/system'
import {
  MAX_PENDING_TASK_SELECTION,
  canSelectPendingTask,
  matchesPendingTaskScope,
  selectedPendingTaskIDs,
} from './runtimeTaskSelection.ts'

function task(id: string, overrides: Partial<RuntimeTask> = {}): RuntimeTask {
  return {
    id,
    queue: 'default',
    type: 'document:process',
    state: 'pending',
    allowed_actions: ['cancel'],
    knowledge_base_id: 'kb-1',
    knowledge_id: 'doc-1',
    retried: 0,
    max_retry: 0,
    ...overrides,
  }
}

test('scope filters match exact IDs and ignore surrounding spaces', () => {
  const item = task('t1', { knowledge_base_id: 'kb-1', knowledge_id: 'doc-1' })
  assert.equal(matchesPendingTaskScope(item, '', ''), true)
  assert.equal(matchesPendingTaskScope(item, ' kb-1 ', ' doc-1 '), true)
  assert.equal(matchesPendingTaskScope(item, 'kb-2', ''), false)
  assert.equal(matchesPendingTaskScope(item, '', 'doc-2'), false)
})

test('only pending tasks advertising cancel are selectable', () => {
  assert.equal(canSelectPendingTask(task('pending')), true)
  assert.equal(canSelectPendingTask(task('active', { state: 'active' })), false)
  assert.equal(canSelectPendingTask(task('no-action', { allowed_actions: [] })), false)
})

test('selected IDs follow visible order, drop hidden or uncancellable rows, and stay bounded', () => {
  const visible = [
    task('first'),
    task('second', { allowed_actions: [] }),
    task('third'),
  ]
  assert.deepEqual(selectedPendingTaskIDs(visible, ['third', 'first', 'hidden']), ['first', 'third'])
  assert.deepEqual(selectedPendingTaskIDs(visible, []), [])

  const many = Array.from({ length: MAX_PENDING_TASK_SELECTION + 5 }, (_, index) => task(`task-${index}`))
  const selected = many.map((item) => item.id)
  assert.equal(selectedPendingTaskIDs(many, selected).length, MAX_PENDING_TASK_SELECTION)
})
