import assert from 'node:assert/strict';
import { test } from 'node:test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { config, installSkill, origin, parse, skillLocation } from '../bin/romimail-ops.mjs';
const version = JSON.parse(fs.readFileSync(new URL('../package.json', import.meta.url), 'utf8')).version;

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
    assert.equal(fs.readFileSync(target, 'utf8'), 'user edit');
    installSkill('codex', { home, env, force: true });
    assert.equal(fs.readFileSync(target, 'utf8'), original);
    assert.equal(installSkill('claude', { home, env }), path.join(home,'.claude','skills','romimail-ops','SKILL.md'));
  } finally { fs.rmSync(home, { recursive: true, force: true }); }
});
