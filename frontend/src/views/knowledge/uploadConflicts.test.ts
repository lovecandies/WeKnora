import assert from 'node:assert/strict'
import test from 'node:test'
import {
  findUploadConflicts,
  partitionUploadFiles,
  uploadFileKey,
  uploadFileLocation,
} from './uploadConflicts.ts'

const file = (name: string, size = 100, relativePath = '') => ({
  name,
  size,
  webkitRelativePath: relativePath,
}) as unknown as File

test('uploadFileLocation mirrors the path-qualified upload fileName form field', () => {
  assert.deepEqual(uploadFileLocation(file('report.pdf'), ''), {
    folderPath: '',
    fileName: 'report.pdf',
  })
  assert.deepEqual(uploadFileLocation(file('report.pdf'), 'handbook/policies'), {
    folderPath: 'handbook/policies',
    fileName: 'report.pdf',
  })
  assert.deepEqual(uploadFileLocation(file('day-one.md', 1, 'handbook/onboarding/day-one.md'), 'archive'), {
    folderPath: 'archive/handbook/onboarding',
    fileName: 'day-one.md',
  })
})

test('findUploadConflicts matches existing file documents in the same folder only', () => {
  const existing = [
    { id: 'k1', type: 'file', file_name: 'report.pdf', folder_path: 'handbook' },
    { id: 'k2', type: 'file', file_name: 'report.pdf', folder_path: '' },
    { id: 'k3', type: 'manual', title: 'notes.md', folder_path: '' },
    { id: 'k4', type: 'file', file_name: 'notes.md', folder_path: '' },
  ]
  const conflicts = findUploadConflicts(
    [file('report.pdf'), file('notes.md')],
    'handbook',
    existing,
  )

  assert.equal(conflicts.size, 1)
  const report = [...conflicts.values()][0]
  assert.equal(report.id, 'k1')
})

test('partitionUploadFiles routes overwrite choices to replacements and keeps the rest', () => {
  const report = file('report.pdf')
  const notes = file('notes.md')
  const reportKey = uploadFileKey(report)
  const conflicts = new Map([
    [reportKey, { id: 'k1', type: 'file', file_name: 'report.pdf' }],
  ])
  const result = partitionUploadFiles(
    [report, notes],
    conflicts,
    { [reportKey]: 'replace' },
  )
  assert.deepEqual(result.files, [notes])
  assert.deepEqual(result.replacements, [{ file: report, knowledgeId: 'k1' }])

  const keep = partitionUploadFiles(
    [report, notes],
    conflicts,
    { [reportKey]: 'keep' },
  )
  assert.deepEqual(keep.files, [report, notes])
  assert.deepEqual(keep.replacements, [])
})
