# RomiMail MCP and Skill

Connect an MCP client to a RomiMail server. You need Node.js 20 or later, a browser and access to your server over HTTPS. The package includes the native client for Windows, Linux and macOS on x64 and ARM64, plus the operator Skill. No Go installation is required.

## Connect Codex

```sh
npm install -g romimail-ops
romimail-ops setup --server https://mail.example.com
```

Replace the server origin with your own RomiMail HTTPS address. `setup` registers the MCP with the installed Codex CLI and installs the Skill into `$CODEX_HOME/skills/romimail-ops` (default `~/.codex/skills/romimail-ops`). Restart the client to load the Skill.

Without a global install:

```sh
npx --yes romimail-ops setup --server https://mail.example.com
```

The registered configuration pins the package version and uses npx, so it never points at a disposable npm cache directory. The first protected tool call opens the browser for device OAuth and field permission selection; the original request resumes after authorization. No passwords, tokens, deployment addresses or private server code are bundled.

## Install only the Skill

```sh
npx --yes romimail-ops install-skill --client codex
npx --yes romimail-ops install-skill --client claude
```

Existing user edits are preserved. Use `--force` only when you intend to replace an edited Skill.

## Other MCP clients

Generate configuration to copy into their settings:

```sh
romimail-ops config --server https://mail.example.com
```

For a direct stdio launch use `romimail-ops mcp --server HTTPS_ORIGIN`. Diagnostics go to stderr; stdout belongs to the MCP protocol. Browser authorization uses the native operating system credential store. Linux needs a working Secret Service/session D-Bus and browser launcher. macOS uses its keychain and `open`. Windows uses Credential Manager and the default browser.

## Upgrade

Upgrade with `npm install -g romimail-ops@latest`, then rerun `setup` to register the new pinned version. Local `setup` requires the Codex CLI; `config` and direct MCP launch work without it.

[Source and build instructions](https://github.com/Enterprise-Self-Hosted-Mail/romimail-ops).
