import type { RuntimeTask } from '@/api/system'

export const MAX_PENDING_TASK_SELECTION = 200

export function matchesPendingTaskScope(
  task: RuntimeTask,
  knowledgeBaseId: string,
  knowledgeId: string,
): boolean {
  const kb = knowledgeBaseId.trim()
  const document = knowledgeId.trim()
  if (kb && task.knowledge_base_id !== kb) return false
  if (document && task.knowledge_id !== document) return false
  return true
}

export function canSelectPendingTask(task: RuntimeTask): boolean {
  return task.state === 'pending' && task.allowed_actions.includes('cancel')
}

export function selectedPendingTaskIDs(
  tasks: readonly RuntimeTask[],
  selectedIDs: readonly string[],
): string[] {
  if (selectedIDs.length === 0) return []
  const selected = new Set(selectedIDs)
  const ids: string[] = []
  for (const task of tasks) {
    if (!canSelectPendingTask(task) || !selected.has(task.id)) continue
    ids.push(task.id)
    if (ids.length >= MAX_PENDING_TASK_SELECTION) break
  }
  return ids
}
