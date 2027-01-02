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
| Catalog compilation | Config is data, rendered with Go templates. No separate compile step or node-facing API. |
| Hiera-style hierarchy | Flat host/role YAML (`defaults` < `role.yaml` < `host.vars` < per-role `vars`). |
| Terraform-style state | Resources declare `state: absent` explicitly. The filebucket remembers history; there is no desired-state database to drift from. |
| Custom expression language | `when:` supports `role:x`, `var:x` and their negations. Nothing else. |
| Remote/agent execution | Run locally on each host. No SSH fan-out until there is a measured need. |
| Parallel apply | Sequential. Parallel CM creates ordering bugs that take years to find. |
| Cookbook/module ecosystem | Roles live in one repo. No dependency resolution, no version constraints. |
| Ruby/Python runtime | Single static Go binary, zero runtime deps. |
| Secret engine | `age` handles encryption outside gofig. Sensitive files redact diffs. |

## Non-negotiable contracts

1. `Check()` is read-only and offline. `gofig run` without `-u` calls it
   without ever calling `Apply()` or contacting the network.
2. `Apply()` returns whether anything changed, so `notify:`, `reload:`, and
   `post_reload:` fire only on actual change.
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

## Ordering and notifications

By default, resources execute in fixed phase order (`users` → `dirs` → `files`
→ `packages` → `services` → `exec`) and declaration order within a phase.

Any resource may declare explicit `before:` and `after:` constraints (a single
resource ID or a list of IDs). The engine topologically sorts resources with
phase and declaration order as the tie-breaker, rejecting unknown IDs and
cycles during `Plan()`.

Any resource may declare `notify:` (a single target or list of `<id>` or
`<id>:<action>`) to trigger a `service`, `docker_service`/`compose`, or `exec`
resource when it changes. Pending notifications are deduplicated per target
(keeping the strongest action, e.g. `recreate` > `restart` > `reload`) and run
once after all resources finish applying.

## Resource set

| Type | Phase | Purpose |
|---|---|---|
| `user` | users | Local Unix users (`useradd`/`usermod`/`userdel`, groups, home, shell, systemd `linger`). |
| `dir` | dirs | Directories (`path`/`paths`, `mode`, `owner`/`group`, `state: present\|absent`). |
| `file` | files | Raw static files, inline content, `age`-decrypted secrets, symlinks (`link:`), or `state: absent`; bucketed before write. |
| `template` | files | Go `text/template`-rendered files from `source` or inline `content`; bucketed before write. |
| `cron` | files | Drop-in `/etc/cron.d/<name>` jobs with `schedule`, `user`, `mailto`, `lock` (`flock`), `jitter`, and `env`. |
| `remote_file` | files | HTTP(S) downloads with SHA-256 verification (`sha256`/`sha256_url`), version tracking, and optional atomic `.tar.gz`/`.tgz`/`.tar`/`.zip` extraction (`strip_components`, `subpath`). |
| `package` (`pkg`) | packages | OS packages (`present`/`absent`) via `apt-get`, `apk`, `dnf`, `yum`, or `synopkg`. |
| `github_release` | packages | Checksum-verified GitHub release binaries pinned by version. |
| `service` | services | systemd unit state (`running`/`stopped`, `enabled`, `daemon_reload`, `validate` command, `notify` reload/restart). |
| `docker_service` (`compose`) | services | Docker Compose stacks (`file`, `env_file`, `project`, `state`, `notify` `up`/`recreate`/`restart`). |
| `exec` | exec | Escape hatch; exactly one guard (`onlyif`, `unless`, `creates`). |
| `homeassistant` | exec | Home Assistant settings over its WebSocket/REST APIs (integrations, Assist, exposures, aliases, areas). |
| `synowebapi` | exec | Synology DSM settings via `synowebapi` get → compare → merge → set. |

Add a native type when the same `exec`/script pattern repeats across roles, or
when a shell guard can't express a read-only `Check()` cleanly. API-backed types
still obey contract 1: `Check()` only reads.

`gofig ha-call` is a CLI helper, not a resource: `reload:` hooks call it to
invoke Home Assistant services so file-change hooks don't need hand-rolled
`curl`.
