import { runDesktop } from '@fpl/desktop-runtime';
import { fileURLToPath } from 'node:url';
import { resolve } from 'node:path';
const root = fileURLToPath(new URL('../', import.meta.url));
void runDesktop({
  title: '思绪工坊', applicationId: 'dsh-thought-workshop', port: 9363,
  python: resolve(root, '.runtime/venv/bin/python'), cwd: root,
  args: ['-m', 'fpl_thought.cli', 'desktop'], path: '/apps/thought-workshop',
  env: {PYTHONPATH: [resolve(root, 'python'), resolve(root, '.runtime/core-source/python')].join(':')},
});
