import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { nativeBinary, targets } from '../bin/romimail-ops.mjs';

for (const target of targets) {
  const [platform, arch] = target.split('-');
  nativeBinary(platform, arch);
}
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const skill = fs.readFileSync(path.join(root, 'skills', 'romimail-ops', 'SKILL.md'), 'utf8');
if (!skill.startsWith('---') || !skill.includes('name: romimail-ops')) throw new Error('Packaged skill is invalid');
console.log('Verified six native binaries and the bundled skill.');
