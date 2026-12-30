import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import test from 'node:test'

const file = fileURLToPath(new URL('profile.mjs', import.meta.url))
const run = (...args) => spawnSync(process.execPath, [file, ...args], { encoding: 'utf8' })

test('only bundled roles produce native tabs', () => {
  const roles = Object.keys(JSON.parse(run().stdout))
  assert.equal(roles.length, 10)
  const profiles = Object.fromEntries(roles.map(name => {
    const p = JSON.parse(run(name).stdout)
    assert.equal(p.name, name)
    assert.equal(p.context, 'fresh')
    assert.ok(p.tools.every(t => /^(read|write|edit|bash|pi__.*|aviral__rex__tools|aviral__files__tools|mcp__.*)$/.test(t)))
    if (p.children.length) assert.match(p.task, /Only main can spawn/)
    return [name, p]
  }))
  assert.deepEqual(profiles.worker.children, ['scout', 'researcher'])
  assert.deepEqual(profiles.professor.children, ['researcher', 'tuicr-review'])
  assert.deepEqual(profiles['research-orchestrator'].children, ['researcher'])
  assert.deepEqual(profiles.scout.tools, ['read', 'aviral__files__tools'])
  assert.ok(profiles.reviser.interactive)
  assert.ok(profiles.researcher.tools.includes('aviral__rex__tools'))
  assert.equal(run('../worker').status, 1)
})
