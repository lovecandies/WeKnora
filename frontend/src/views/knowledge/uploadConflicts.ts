import type { UploadFileReplacement } from '@/stores/uploadConfirm'
import { buildUploadFileName, type UploadFileLike } from './folderTree'

export interface UploadConflictKnowledge {
  id: string
  type?: string
  file_name?: string
  title?: string
  file_size?: number
  parse_status?: string
  folder_path?: string
}

export type UploadConflictDecision = 'keep' | 'replace'

export interface UploadFileLocation {
  folderPath: string
  fileName: string
}

export function uploadFileKey(file: UploadFileLike & { size?: number }): string {
  const path = file.webkitRelativePath || ''
  return `${path || file.name}\0${file.size ?? 0}`
}

export function normalizeUploadFolderPath(path?: string): string {
  return (path || '').split('/').filter(Boolean).join('/')
}

export function uploadFileLocation(file: UploadFileLike, targetFolder: string): UploadFileLocation {
  const path = buildUploadFileName(file, targetFolder)
  if (!path) return { folderPath: '', fileName: file.name }
  const segments = path.split('/').filter(Boolean)
  const fileName = segments.pop() || file.name
  return { folderPath: segments.join('/'), fileName }
}

export function isReplaceableFileKnowledge(row: UploadConflictKnowledge): boolean {
  return Boolean(row.id)
    && (row.type === undefined || row.type === '' || row.type === 'file')
    && Boolean((row.file_name || row.title || '').trim())
}

export function findUploadConflicts(
  files: readonly File[],
  targetFolder: string,
  existing: readonly UploadConflictKnowledge[],
): Map<string, UploadConflictKnowledge> {
  const byLocation = new Map<string, UploadConflictKnowledge>()
  for (const row of existing) {
    if (!isReplaceableFileKnowledge(row)) continue
    const fileName = (row.file_name || row.title || '').trim()
    const key = `${normalizeUploadFolderPath(row.folder_path)}\0${fileName}`
    if (!byLocation.has(key)) byLocation.set(key, row)
  }
  const conflicts = new Map<string, UploadConflictKnowledge>()
  for (const file of files) {
    const location = uploadFileLocation(file, targetFolder)
    const row = byLocation.get(`${location.folderPath}\0${location.fileName}`)
    if (row) conflicts.set(uploadFileKey(file), row)
  }
  return conflicts
}

export function partitionUploadFiles(
  files: readonly File[],
  conflicts: ReadonlyMap<string, UploadConflictKnowledge>,
  decisions: Readonly<Record<string, UploadConflictDecision>>,
): { files: File[]; replacements: UploadFileReplacement[] } {
  const regularFiles: File[] = []
  const replacements: UploadFileReplacement[] = []
  for (const file of files) {
    const key = uploadFileKey(file)
    const existing = conflicts.get(key)
    if (existing && decisions[key] === 'replace') {
      replacements.push({ file, knowledgeId: existing.id })
    } else {
      regularFiles.push(file)
    }
  }
  return { files: regularFiles, replacements }
}
