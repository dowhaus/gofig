# Design decisions

This document exists so future-me does not re-litigate the past fifteen years
of Puppet and Chef. Added features require a reason that is written here first.

## Trust model

- No server, no agent, no CA. GitHub is the source of truth; each host has one
  read-only deploy key at `/etc/gofig/deploy_key`.
- Revocation is deleting a deploy key. There is no certificate to reissue.
- What we give up: central audit and fleet fan-out. Compensate with apprun run
  summaries on each host and per-run bucket manifests. Keep an offline mirror
  of the config repo in the backup so a rebuild does not depend on GitHub
  availability.

## Deliberately absent

| Feature | Why not |
|---|---|
| Dependency graph / DAG | Fixed phases (files → packages → services → exec) plus declaration order. Graphs produce cycles and 2am ordering bugs. |
| Notify/subscribe event bus | `reload:` on the file resource fires only when that file changed. Locally visible, no propagation chain. |
| Catalog compilation | Config is data, rendered with Go templates. No separate compile step or node-facing API. |
| Hiera-style hierarchy | One flat YAML file: `identity → hosts → roles`. Merge precedence is a source of surprises. |
| Terraform-style state | Resources declare `state: absent` explicitly. The filebucket remembers history; there is no desired-state database to drift from. |
| Custom expression language | `when:` supports `role:x`, `var:x` and their negations. Nothing else. |
| Remote/agent execution | Run locally on each host. No SSH fan-out until there is a measured need. |
| Parallel apply | Sequential. Parallel CM creates ordering bugs that take years to find. |
| Cookbook/module ecosystem | Roles are lists in one file. No dependency resolution, no version constraints. |
| Ruby/Python runtime | Single static Go binary, zero runtime deps. |
| Secret engine | `age` handles encryption outside gofig. The tool only redacts values from logs (planned). |

## Non-negotiable contracts

1. `Check()` is read-only. `gofig run` without `-u` calls it without ever
   calling `Apply()`.
2. `Apply()` returns whether anything changed, so `reload:` and notifications
   fire exactly once.
3. Every `exec` has exactly one guard: `onlyif`, `unless`, or `creates`.
   Unguarded exec is a validation error, not a warning.
4. Files are written to a temp file, synced, then renamed. The filebucket is
   written and synced BEFORE the target is touched.
5. Fail fast, but print everything that already changed before exiting.
6. The CLI defaults to dry-run. `init`, `sync`, `run`, `revert`, `gc`,
   `self-update`, `backup`, and `ha-call` write only with `-u` / `--update`;
   `history` and `doctor` are always read-only. There is no `--dry-run` flag.
7. The config checkout is a managed mirror updated explicitly by `gofig sync`.
   `gofig sync -u` hard-resets it to the upstream commit and removes untracked
   files. `gofig run` reads only the local config directory and never touches
   git or the network, so convergence works offline.

## Resource set

Executed in fixed phases (files → packages → services → exec), declaration
order within a phase.

| Type | Phase | Purpose |
|---|---|---|
| `file` | files | Content/template/`age`-decrypted files with mode/owner, bucketed before write; `reload:`/`post_reload:` hooks. |
| `github_release` | files | Checksum-verified release binaries pinned by version. |
| `pkg` | packages | OS packages via the detected manager (`apt-get`, `apk`, `dnf`, `yum`, `synopkg`). Batched into one install call except where the manager can't (`synopkg`). |
| `service` | services | systemd unit state. |
| `compose` | services | Docker Compose stacks. |
| `exec` | exec | Escape hatch; exactly one guard. |
| `homeassistant` | exec | Home Assistant settings over its WebSocket/REST APIs (integrations, Assist, exposures, aliases, areas). Replaced the standalone `hasync` binary. |
| `synowebapi` | exec | Synology DSM settings via `synowebapi` get → compare → merge → set. |

Add a native type when the same `exec`/script pattern repeats across roles, or
when a shell guard can't express a read-only `Check()` cleanly. API-backed types
still obey contract 1: `Check()` only reads.

`gofig ha-call` is a CLI helper, not a resource: `reload:` hooks call it to
invoke Home Assistant services so file-change hooks don't need hand-rolled
`curl`.

## When to stop using this

If the config grows past roughly 20 resources, a third host needs fan-out, or
you find yourself adding a graph, stop. Adopt Ansible or Puppet and keep the
filebucket format and the private config repo; both are tool-agnostic.
