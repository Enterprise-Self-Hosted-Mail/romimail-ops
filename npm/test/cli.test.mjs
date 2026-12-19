import assert from 'node:assert/strict';
import { test } from 'node:test';
import { execFileSync, spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { config, installSkill, origin, parse, skillLocation } from '../bin/romimail-ops.mjs';
const version = JSON.parse(fs.readFileSync(new URL('../package.json', import.meta.url), 'utf8')).version;

test('npm bin symlink invokes the CLI', { skip: process.platform === 'win32' }, (t) => {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'romimail-bin-'));
  const bin = path.join(home, 'romimail-ops');
  t.after(() => {
    fs.unlinkSync(bin);
    fs.rmdirSync(home);
  });
  fs.symlinkSync(fileURLToPath(new URL('../bin/romimail-ops.mjs', import.meta.url)), bin);
  const output = execFileSync(process.execPath, [bin, '--version'], { encoding: 'utf8' });
  assert.equal(output.trim(), `romimail-ops ${version}`);
});

test('only accepts an HTTPS origin without embedded credentials or extra URL components', () => {
  assert.equal(origin('https://mail.example.invalid:8443/'), 'https://mail.example.invalid:8443');
  for (const value of ['http://localhost', 'https://user:password@mail.example.invalid', 'https://mail.example.invalid/path', 'https://mail.example.invalid/?secret=x', 'https://mail.example.invalid/#x']) {
    assert.throws(() => origin(value));
  }
});

test('client configuration pins package version and has no OAuth token', () => {
  const entry = config('https://mail.example.invalid').mcpServers['romimail-ops'];
  assert.equal(entry.command, 'npx');
  assert.deepEqual(entry.args.slice(0, 3), ['--yes', '--package', `romimail-ops@${version}`]);
  assert.equal(entry.args.at(-1), 'https://mail.example.invalid');
  assert.ok(!('env' in entry));
  assert.throws(() => parse(['mcp','--server','a','--server','b']));
  assert.throws(() => parse(['mcp','--token','secret']));
});

test('skill installation uses the selected client directory and preserves user edits', () => {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'romimail-skill-test-'));
  try {
    const env = { CODEX_HOME: path.join(home, 'custom-codex') };
    assert.equal(skillLocation('codex', home, env), path.join(home,'custom-codex','skills','romimail-ops'));
    const target = installSkill('codex', { home, env });
    const original = fs.readFileSync(target, 'utf8');
    assert.match(original, /name: romimail-ops/);
    assert.equal(installSkill('codex', { home, env }), target);
    fs.writeFileSync(target, 'user edit');
    assert.throws(() => installSkill('codex', { home, env }), /already differs/);
    const cli = fileURLToPath(new URL('../bin/romimail-ops.mjs', import.meta.url));
    const setup = spawnSync(process.execPath, [cli, 'setup', '--server', 'https://mail.example.invalid'], {
      cwd: home, env: { ...env, PATH: home }, encoding: 'utf8',
    });
    assert.equal(setup.status, 1);
    assert.match(setup.stderr, /already differs/);
    assert.equal(fs.readFileSync(target, 'utf8'), 'user edit');
    installSkill('codex', { home, env, force: true });
    assert.equal(fs.readFileSync(target, 'utf8'), original);
    assert.equal(installSkill('claude', { home, env }), path.join(home,'.claude','skills','romimail-ops','SKILL.md'));
  } finally { fs.rmSync(home, { recursive: true, force: true }); }
});
