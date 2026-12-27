import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const source = readFileSync(
  new URL('./SandboxConfigEditorDrawer.vue', import.meta.url), 'utf8')

test('template status polls never carry ensure_standard', () => {
  assert.match(
    source,
    /ensure_standard: opts\.ensureStandard \|\| \(!opts\.silent && ensureFirstParty && !opts\.replaceStandard && !opts\.replaceDesktop && !opts\.ensureDesktop\)/,
  )
})

test('the poll timer is the only silent loadTemplates caller', () => {
  assert.equal(source.match(/loadTemplates\(\{ silent: true \}\)/g)?.length, 1)
  assert.match(source, /scheduleTemplatePolling\(\) \{\s*\n\s*stopTemplatePolling\(\)/)
})

test('create routes to replace while a failed first-party card is listed', () => {
  assert.match(source, /function failedTemplateOf\(kind: 'standard' \| 'desktop'\)/)
  assert.match(source, /if \(failedTemplateOf\('standard'\)\) return loadTemplates\(\{ replaceStandard: true \}\)/)
  assert.match(source, /if \(failedTemplateOf\('desktop'\)\) return loadTemplates\(\{ replaceDesktop: true \}\)/)
})
