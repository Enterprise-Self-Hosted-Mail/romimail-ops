import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { spawnSync } from 'node:child_process';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const source = path.dirname(root);
const pkg = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8'));
const targets = [['windows','amd64','win32-x64'],['windows','arm64','win32-arm64'],['linux','amd64','linux-x64'],['linux','arm64','linux-arm64'],['darwin','amd64','darwin-x64'],['darwin','arm64','darwin-arm64']];
const manifest = { version: pkg.version, sha256: {} };
for (const [GOOS, GOARCH, name] of targets) {
  const filename = `romimail-ops${GOOS === 'windows' ? '.exe' : ''}`;
  const destination = path.join(root, 'native', name, filename);
  fs.mkdirSync(path.dirname(destination), { recursive: true });
  const result = spawnSync('go', ['build', '-mod=readonly', '-trimpath', '-buildvcs=false', '-ldflags', `-s -w -X main.version=${pkg.version}`, '-o', destination, '.'], {
    cwd: source, stdio: 'inherit', env: { ...process.env, CGO_ENABLED: '0', GOOS, GOARCH, GOFLAGS: '-p=4' },
  });
  if (result.error || result.status !== 0) throw new Error(`Go build failed for ${name}: ${result.error?.message ?? result.status}`);
  fs.chmodSync(destination, 0o755);
  manifest.sha256[`${name}/${filename}`] = createHash('sha256').update(fs.readFileSync(destination)).digest('hex');
  console.log(`Built ${name}`);
}
fs.writeFileSync(path.join(root, 'native', 'manifest.json'), JSON.stringify(manifest, null, 2)+'\n');
const skill = [path.join(source,'skills','romimail-ops','SKILL.md'),path.resolve(source,'../../.agents/skills/romimail-ops/SKILL.md')].find(fs.existsSync);
if (!skill) throw new Error('Canonical RomiMail skill is missing');
fs.mkdirSync(path.join(root, 'skills', 'romimail-ops'), { recursive: true });
fs.copyFileSync(skill, path.join(root, 'skills', 'romimail-ops', 'SKILL.md'));
