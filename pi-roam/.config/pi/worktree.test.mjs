import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, realpathSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';

test('create, reuse and reopen only managed branches', t => {
  const home = realpathSync(mkdtempSync(join(tmpdir(), 'worktree-')));
  t.after(() => rmSync(home, { recursive: true, force: true }));
  const repo = join(home, 'test repo');
  mkdirSync(repo);
  const run = (cwd, bin, ...args) => execFileSync(bin, args, {
    cwd, env: { ...process.env, HOME: home, GIT_CONFIG_GLOBAL: '/dev/null' }, encoding: 'utf8', stdio: 'pipe',
  }).trim();
  const git = (...args) => run(repo, 'git', ...args);
  const open = (cwd, ...args) => JSON.parse(run(cwd, process.execPath, join(import.meta.dirname, 'worktree.mjs'), ...args));
  git('init', '-b', 'main');
  git('-c', 'user.name=test', '-c', 'user.email=test@example.org', 'commit', '--allow-empty', '-m', 'base');
  git('branch', 'fix/external');
  assert.throws(() => open(repo, 'fix/external'), /unmanaged/);
  assert.throws(() => open(repo, '../bad'));
  assert.throws(() => open(repo, 'topic', 'missing'));
  const first = open(repo, 'Dark Mode');
  assert.equal(first.branch, 'feat/dark-mode');
  assert.equal(first.status, 'create');
  assert.deepEqual(open(repo, first.branch), { ...first, status: 'reuse' });
  assert.deepEqual(open(first.path, 'other'), { ...first, status: 'linked' });
  git('worktree', 'remove', first.path);
  assert.deepEqual(open(repo, first.branch), { ...first, status: 'reopen' });
  assert.equal(git('branch', '--show-current'), 'main');
  rmSync(first.path, { recursive: true });
  assert.throws(() => open(repo, first.branch), /Stale/);
});
