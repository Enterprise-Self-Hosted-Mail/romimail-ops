import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { nativeBinary, targets } from '../bin/romimail-ops.mjs';

if (process.platform !== 'linux') throw new Error('Create the Linux distribution on Linux or WSL.');

for (const target of targets) {
  const [platform, arch] = target.split('-');
  nativeBinary(platform, arch);
}
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const skill = fs.readFileSync(path.join(root, 'skills', 'romimail-ops', 'SKILL.md'), 'utf8');
if (!skill.startsWith('---') || !skill.includes('name: romimail-ops')) throw new Error('Packaged skill is invalid');
console.log('Verified both Linux binaries and the bundled skill.');
