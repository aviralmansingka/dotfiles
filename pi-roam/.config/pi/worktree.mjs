import { execFileSync } from 'node:child_process';
import { existsSync, realpathSync } from 'node:fs';
import { homedir } from 'node:os';
import { basename, join } from 'node:path';

function git(...args) {
  return execFileSync('git', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trimEnd();
}

function open(topic, base = 'main', cleanup = false, confirmation) {
  const root = realpathSync(git('rev-parse', '--show-toplevel'));
  const trees = git('worktree', 'list', '--porcelain', '-z').split('\0\0').map(record => {
    const [path, ...fields] = record.split('\0');
    return { path: path.slice('worktree '.length), fields };
  });
  const primary = trees[0].path;
  if (root !== realpathSync(primary)) {
    if (cleanup) throw Error('Run cleanup from the primary checkout');
    return { path: root, branch: git('branch', '--show-current') || 'HEAD', status: 'linked' };
  }
  const raw = topic?.trim().toLowerCase() || '';
  const [type, slug] = raw.includes('/') ? [raw.split('/')[0], raw.slice(raw.indexOf('/') + 1)] : ['feat', raw];
  const branch = `${type}/${slug.trim().replace(/\s+/g, '-').replace(/-+/g, '-').replace(/^-|-$/g, '')}`;
  if (!/^(feat|fix|explore|chore|task)\/[a-z0-9][a-z0-9._-]*$/.test(branch)) throw Error('Invalid type/slug');
  git('check-ref-format', `refs/heads/${branch}`);
  if (branch === base) throw Error('Branch must differ from base');
  const ref = `refs/heads/${branch}`;
  const key = `branch.${branch}.piWorktree`;
  const existing = trees.find(t => t.fields.includes(`branch ${ref}`));
  const dir = join(homedir(), '.local/share/rex/worktrees', basename(primary), branch.replace('/', '-'));
  const path = existing?.path ?? dir;
  const exists = git('for-each-ref', '--format=%(refname)', ref).split('\n').includes(ref);
  if (exists || existing) {
    const marker = git('config', '--local', '--get', '--default', 'none', key);
    if (marker !== 'pi-worktree' || path === primary) throw Error(`Refusing unmanaged checkout: ${branch}`);
  }
  if (existing) {
    if (!exists || !existsSync(path) || realpathSync(path) !== realpathSync(dir) ||
        git('-C', path, 'symbolic-ref', 'HEAD') !== ref ||
        git('-C', path, 'rev-parse', '--path-format=absolute', '--git-common-dir') !== git('rev-parse', '--path-format=absolute', '--git-common-dir')) {
      throw Error(`Stale or unexpected checkout: ${path}`);
    }
    if (!cleanup) return { branch, path, status: 'reuse' };
    if (git('config', '--local', '--get', '--default', 'no', `branch.${branch}.roamManaged`) !== 'yes') {
      throw Error('Only Roam-created branches can be removed');
    }
    if (git('-C', path, 'status', '--porcelain', '--ignored', '--untracked-files=normal')) {
      throw Error('Worktree contains changes, untracked or ignored files');
    }
    const commit = git('show-ref', '--verify', '--hash', ref);
    git('merge-base', '--is-ancestor', commit, 'refs/heads/main');
    if (!confirmation) return { branch, path, commit, status: 'preview' };
    if (confirmation !== commit) throw Error('Branch changed since preview');
    git('worktree', 'remove', path);
    git('branch', '-d', '--', branch);
    return { branch, path, commit, status: 'removed' };
  }
  if (cleanup) throw Error('No checkout to remove');
  if (existsSync(path)) throw Error(`Destination exists: ${path}`);
  if (exists) git('worktree', 'add', path, branch);
  else {
    git('check-ref-format', `refs/heads/${base}`);
    const commit = git('show-ref', '--verify', '--hash', `refs/heads/${base}`);
    git('worktree', 'add', '-b', branch, path, commit);
    git('config', '--local', key, 'pi-worktree');
    git('config', '--local', `branch.${branch}.roamManaged`, 'yes');
  }
  return { branch, path, status: exists ? 'reopen' : 'create' };
}

try {
  const [arg, value, commit] = process.argv.slice(2);
  console.log(JSON.stringify(arg === '--cleanup' ? open(value, 'main', true, commit) : open(arg, value)));
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
}
