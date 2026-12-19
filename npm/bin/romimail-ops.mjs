#!/usr/bin/env node
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import spawn from 'cross-spawn';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const pkg = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8'));
export const targets = ['win32-x64', 'win32-arm64', 'linux-x64', 'linux-arm64', 'darwin-x64', 'darwin-arm64'];

export function origin(value) {
  let url;
  try { url = new URL(value); } catch { throw new Error('--server requires an HTTPS origin'); }
  if (url.protocol !== 'https:' || !url.hostname || url.username || url.password || url.search || url.hash || url.pathname !== '/') {
    throw new Error('--server requires an HTTPS origin without a path, credentials, query or fragment');
  }
  return url.origin;
}

export function parse(args) {
  const command = args.shift() ?? 'help';
  const options = {};
  while (args.length) {
    const flag = args.shift();
    if (flag === '--force') { options.force = true; continue; }
    if (!['--server', '--client'].includes(flag) || !args.length || options[flag.slice(2)] !== undefined) {
      throw new Error(`Unknown, repeated or incomplete option: ${flag}`);
    }
    options[flag.slice(2)] = args.shift();
  }
  return { command, options };
}

export function config(server) {
  return { mcpServers: { 'romimail-ops': {
    command: 'npx', args: ['--yes', '--package', `${pkg.name}@${pkg.version}`, 'romimail-ops', 'mcp', '--server', origin(server)],
  } } };
}

export function skillLocation(client = 'codex', home = os.homedir(), env = process.env) {
  if (client === 'codex') return path.resolve(env.CODEX_HOME || path.join(home, '.codex'), 'skills', 'romimail-ops');
  if (client === 'claude') return path.join(home, '.claude', 'skills', 'romimail-ops');
  throw new Error('--client must be codex or claude');
}

function prepareSkill(client, { force = false, home, env } = {}) {
  const directory = skillLocation(client, home, env);
  const target = path.join(directory, 'SKILL.md');
  for (const candidate of [directory, target]) {
    try { if (fs.lstatSync(candidate).isSymbolicLink()) throw new Error(`Refusing to replace a symlink: ${candidate}`); }
    catch (error) { if (error.code !== 'ENOENT') throw error; }
  }
  const bytes = fs.readFileSync(path.join(root, 'skills', 'romimail-ops', 'SKILL.md'));
  if (fs.existsSync(target)) {
    if (fs.readFileSync(target).equals(bytes)) return { target };
    if (!force) throw new Error(`Skill already differs at ${target}; use --force to replace it explicitly`);
  }
  return { directory, target, bytes };
}

export function installSkill(client, { force = false, home, env } = {}) {
  const { directory, target, bytes } = prepareSkill(client, { force, home, env });
  if (!bytes) return target;
  fs.mkdirSync(directory, { recursive: true, mode: 0o700 });
  const temporary = path.join(directory, `.SKILL.${process.pid}.${Date.now()}.tmp`);
  fs.writeFileSync(temporary, bytes, { flag: 'wx', mode: 0o600 });
  try {
    if (force) fs.renameSync(temporary, target);
    else fs.linkSync(temporary, target);
  }
  finally { if (fs.existsSync(temporary)) fs.unlinkSync(temporary); }
  return target;
}

export function nativeBinary(platform = process.platform, arch = process.arch) {
  const target = `${platform}-${arch}`;
  if (!targets.includes(target)) throw new Error(`Unsupported platform: ${target}`);
  const name = `romimail-ops${platform === 'win32' ? '.exe' : ''}`;
  const binary = path.join(root, 'native', target, name);
  const manifest = JSON.parse(fs.readFileSync(path.join(root, 'native', 'manifest.json'), 'utf8'));
  const relative = `${target}/${name}`;
  const actual = createHash('sha256').update(fs.readFileSync(binary)).digest('hex');
  if (manifest.version !== pkg.version || manifest.sha256[relative] !== actual) throw new Error('Bundled MCP binary failed its integrity check');
  if (platform === process.platform && platform !== 'win32' && !(fs.statSync(binary).mode & 0o111)) fs.chmodSync(binary, 0o755);
  return binary;
}

function execute(command, args, options = {}) {
  const child = spawn.sync(command, args, { stdio: 'inherit', windowsHide: true, ...options });
  if (child.error) throw new Error(`${command}: ${child.error.message}`);
  if (child.signal) throw new Error(`${command} stopped by ${child.signal}`);
  return child.status ?? 1;
}

export function run(args) {
  const { command, options } = parse([...args]);
  if (['help', '--help', '-h'].includes(command)) {
    console.log(`RomiMail MCP ${pkg.version}\n\nromimail-ops setup --server HTTPS_ORIGIN\nromimail-ops mcp --server HTTPS_ORIGIN\nromimail-ops install-skill --client codex|claude [--force]\nromimail-ops config --server HTTPS_ORIGIN\nromimail-ops --version\n\nsetup registers the MCP and installs its skill for Codex.\nNo server address or credentials are bundled; browser OAuth runs when a tool needs authorization.`);
    return 0;
  }
  if (['--version', '-V'].includes(command)) { console.log(`${pkg.name} ${pkg.version}`); return 0; }
  if (command === 'install-skill') { console.log(installSkill(options.client ?? 'codex', options)); return 0; }
  if (command === 'config') { console.log(JSON.stringify(config(options.server), null, 2)); return 0; }
  if (command === 'mcp') {
    const server = origin(options.server ?? process.env.ROMIMAIL_BASE_URL);
    return execute(nativeBinary(), [], { env: { ...process.env, ROMIMAIL_BASE_URL: server } });
  }
  if (command === 'setup') {
    if (options.client && options.client !== 'codex') throw new Error('setup currently supports Codex; use config and install-skill for other clients');
    const entry = config(options.server).mcpServers['romimail-ops'];
    // Check for local conflicts before changing the client's MCP registration.
    prepareSkill('codex', options);
    const status = execute('codex', ['mcp', 'add', 'romimail-ops', '--', entry.command, ...entry.args]);
    if (status !== 0) return status;
    console.log(`Skill installed: ${installSkill('codex', options)}`);
    console.log('Restart the client to load the skill. The first protected tool call opens browser authorization.');
    return 0;
  }
  throw new Error(`Unknown command: ${command}`);
}

if (import.meta.main ?? (process.argv[1] && fs.existsSync(process.argv[1]) &&
    import.meta.url === pathToFileURL(fs.realpathSync(process.argv[1])).href)) {
  try { process.exitCode = run(process.argv.slice(2)); }
  catch (error) { console.error(error.message); process.exitCode = 1; }
}
