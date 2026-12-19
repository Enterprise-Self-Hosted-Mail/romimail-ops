# RomiMail operator client

Use RomiMail from Codex or another MCP client. The CLI starts a local stdio process and connects it to your own server. You need Node.js 20 or later and the Codex CLI for the following setup.

```sh
npm install -g romimail-ops@latest
romimail-ops setup --server https://mail.example.com
```

Replace the example with your HTTPS origin and restart Codex. On the first protected request, use your browser to review the server and grant the required permissions. For other clients, run `romimail-ops config --server https://mail.example.com`. See the [installation guide](npm/README.md) for supported platforms, OS credential storage, Skill installation and upgrades.

## Build from source

Use the Go version in [go.mod](go.mod) and Node.js 24 on Linux, macOS or WSL to preserve executable permissions in the package.

```sh
go test ./...
cd npm
npm ci
npm run build
npm test
npm pack
```

The build cross-compiles six client binaries, records their SHA-256 checksums and bundles the operator Skill. Packaging verifies all six binaries and the Skill. Cross-compilation alone does not verify runtime behavior on each platform.

The public repository contains the client source, wrapper, Skill, tests and publishing workflow. The server, deployment configuration, credentials and mailbox data are excluded. Version tags trigger npm trusted publishing. Package metadata and Git history may expose the publisher identity. See [package metadata](npm/package.json) for licensing.
