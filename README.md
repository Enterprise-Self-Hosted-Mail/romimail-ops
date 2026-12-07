# RomiMail operator MCP

This directory owns the Go MCP client and its npm distribution. The agent Skill is maintained at `.agents/skills/romimail-ops/SKILL.md` in the private workspace and exported as `skills/romimail-ops/SKILL.md` in the public repository.

The [published v0.1.0 assets](https://github.com/Enterprise-Self-Hosted-Mail/romimail-ops/releases/tag/v0.1.0) include the npm tarball, standalone Skill ZIP and checksums. Package contents exclude deployment data and credentials. Public npm metadata includes the publisher account and account email; GitHub also exposes commit attribution. This is not an anonymous release. See the [audited release contents](https://github.com/Enterprise-Self-Hosted-Mail/mail-server-releases/blob/main/docs/RELEASE-CONTENTS.md).

The public repository contains only this operator client, npm command wrapper, Skill, tests and release tooling. It does not contain the private RomiMail server, deployment data, credentials or source Git history.

## Install

```sh
npm install -g romimail-ops
romimail-ops setup --server https://mail.example.com
```

Use your own server origin. This registers a version-pinned stdio MCP with Codex and installs the Skill. `romimail-ops install-skill --client codex` or `--client claude` installs only the Skill; `romimail-ops config --server HTTPS_ORIGIN` prints configuration for other MCP clients. See [npm usage](npm/README.md) for authorization, operating system requirements and upgrade instructions.

## Build and publish

Use the Go version declared in go.mod and Node.js 22.14 or newer for publishing. Create the tarball on Linux/macOS or WSL so its Unix binaries retain executable permission. Windows can publish the completed tarball:

```sh
go test ./...
cd npm
npm ci
npm run build
npm test
npm pack
```

Build creates six binaries and a SHA-256 manifest, and copies the canonical Skill into the npm payload. `npm pack` verifies every binary and the Skill before creating the archive. Runtime installation has no lifecycle download or compilation step.

The public repository's `publish.yml` workflow builds/tests on version tags, publishes the npm package through npm trusted publishing, and attaches the npm tarball, standalone Skill ZIP and checksums to the matching GitHub Release. Configure npm's trusted publisher for owner `Enterprise-Self-Hosted-Mail`, repository `romimail-ops`, workflow `publish.yml`, with publish permission. No long-lived npm token needs to be copied into GitHub.

In the private server workspace, `scripts/enterprise/export-ops.mjs` exports an explicit client-only file allowlist. The `publish-ops.yml` workflow syncs these files to the public repository when the client or Skill changes on main, using the private repository secret `OPS_PUBLIC_TOKEN` (or the existing `RELEASE_TOKEN` when permitted). Scope it to this public repository with Contents and Workflows read/write access. It creates the package version tag once the initial npm publication is available. Bump npm/package.json and keep its lockfile in sync for the next public release; private server source and Git history are never mirrored.

Windows runtime tests run separately. Linux and Windows are tested locally during publication; macOS/ARM64 binaries are cross-compiled and need their own real-machine runtime acceptance.
