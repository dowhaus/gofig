# gofig

Declarative, idempotent configuration management in a single Go binary. Desired
state lives in a private git repository; each host authenticates with a
read-only GitHub deploy key and converges on a timer.

See [DESIGN.md](DESIGN.md) for architecture and scope.

## Install on a new host

```sh
# Latest release with checksum verification (for a pinned release, replace
# `releases/latest/download` with `releases/download/vX.Y.Z`).
curl -fsSLO https://github.com/dowhaus/gofig/releases/latest/download/gofig_linux_amd64.tar.gz
curl -fsSLO https://github.com/dowhaus/gofig/releases/latest/download/checksums.txt
sha256sum -c checksums.txt --ignore-missing
tar -xzf gofig_linux_amd64.tar.gz gofig
sudo install -m0755 gofig /usr/local/bin/gofig

# Bootstrap the host. Creates /etc/gofig (0700), generates /etc/gofig/deploy_key
# and /etc/gofig/age.key, creates /etc/gofig/identity, configures the config repo
# remote, and prints the deploy public key, age public key, and GitHub deploy keys URL.
# SSH host keys are stored in /etc/gofig/known_hosts (beside --key), isolated from ~/.ssh/known_hosts.
sudo gofig init -u -r git@github.com:<org>/<config-repo>.git
# Paste the printed public key into the repo's Settings → Deploy keys (read-only).
# Optionally map the printed host UUID under identity: in gofig.yaml for host-specific roles.

sudo gofig sync --diff --plan  # fetch, preview diff and upstream resource plan; leaves checkout untouched
sudo gofig sync -u             # fetch and pull/reset the managed checkout to upstream
sudo gofig run                 # plan drift against local config; never writes or hits the network
sudo gofig run -u              # converge against local config
```

Keep your current SSH session open the first time an sshd drop-in is enforced.
Test a fresh login before closing it.

## Commands

Every command is read-only unless `-u` / `--update` is passed. This is the
default apprun dry-run mode, not a gofig-specific `--dry-run` flag.

| Command | Meaning |
|---|---|
| `gofig init -u -r <repo-url>` | Create `/etc/gofig` (`0700`), generate `/etc/gofig/deploy_key` and `/etc/gofig/age.key` if missing, create `/etc/gofig/identity`, and initialize the config repo remote (offline; `gofig sync -u` pulls). |
| `gofig sync [--diff] [--plan]` | Fetch upstream, report pending updates and dirty state (`--diff` / `-d` prints unified diff, `--plan` / `-p` plans drift against the upstream commit). Leaves worktree untouched. |
| `gofig sync -u` | Fetch, hard-reset the managed checkout to upstream, and remove untracked files. |
| `gofig run [--diff]` | Plan drift against the local config directory (`--diff` / `-d` or `--verbose` prints file diffs). Never writes or touches git/network. |
| `gofig run -u [-y] [--diff]` | Converge drift against the local config directory. |
| `gofig history` | List filebucket entries. |
| `gofig revert -u --hash <hash> --target <path>` | Restore a bucket entry to a target path. |
| `gofig gc -u [--keep 20] [--age 720h]` | Prune old bucket entries. |
| `gofig doctor` | Check config, identity, deploy key, `git`, `ssh`, `systemctl`, and `sshd -t`. |
| `gofig backup [-u] [--target <name>] [--backup-config <file>]` | Plan or run declarative host backups (SQLite `.backup` with lock timeout/retries, Docker Postgres dumps, tar archives, and retention pruning). |
| `gofig self-update [-u]` | Check GitHub Releases for a newer `gofig` binary; with `-u`, verify SHA-256 checksum and atomically replace the running binary. |
| `gofig ha-call [-u] --env-file <file> -s <domain.service> [--data k=v]` | Call Home Assistant services in order (e.g. from `reload:` hooks). Reads `HASS_URL`/`HASS_TOKEN` from the environment or `--env-file`; skips with a warning when missing unless `--strict`. `--data` values that parse as JSON are sent typed. |

Global flags: `--config-dir`, `--bucket`, `--key`, `-y`. apprun also provides
`--config` for an appconf config file, `--env`, `--update` / `-u`,
`--log-level`, `--log-format`, `--verbose` / `-v`, `--quiet` / `-q`, and
summary/output flags.

`gofig sync` fetches the upstream commit and compares it with the local
checkout. Without `-u` it leaves the worktree untouched and reports whether an
update is available or the checkout is dirty; pass `--diff` / `-d` to print the
unified diff and `--plan` / `-p` to extract the upstream commit to a temporary
directory and plan resource drift against it. With `-u` it hard-resets the
checkout to upstream and removes untracked files. On released binaries, `sync`
also performs a best-effort check for newer `gofig` releases and prints a
notice without failing or auto-installing.

`gofig run` reads only the local config directory and never invokes git or
contacts the network, so hosts can still converge when GitHub is unreachable.
Pass `--sync` to sync the config repo first; with `--sync -u` on a released
binary, `gofig` also updates itself (to `gofig_version` from `gofig.yaml`, or
the latest release when unpinned) and re-execs before parsing roles so new
resource types take effect in the same run.
Without `-u` it plans and prints drift (pass `--diff` / `-d` or `--verbose` to
include unified diffs for drifted files); with `-u` it applies changes, asking
for confirmation unless `-y` / `--yes` is passed.

## Config format

The config repository uses `gofig.yaml` for repo-wide defaults, `hosts/<name>.yaml`
for host identities, roles, and vars, `roles/<name>/role.yaml` for self-contained
roles and their templates/files, and `secrets/` for `age`-encrypted files (inline
`identity:`, `hosts:`, and `roles:` in `gofig.yaml` are also still supported):

```text
gofig.yaml
hosts/
  media-01.yaml
roles/
  common/
    role.yaml
  sshd/
    role.yaml
    00-gofig.conf.tmpl
secrets/
  app.env.age
```

`gofig.yaml` (optional `defaults:`):

```yaml
version: 1
defaults:
  roles: [common]                # optional: applied to all hosts
```

`hosts/media-01.yaml`:

```yaml
id: <host-uuid>                  # optional: matched against /etc/gofig/identity (fallback: hostname)
vars:
  fqdn: media.example.com
roles:
  - sshd
  - plex:
      vars:
        gpu: true
```

`roles/sshd/role.yaml`:

```yaml
vars:                            # optional role defaults
  permit_root: "no"
resources:
  - id: admin-user
    user:
      name: admin
      shell: /bin/bash
      groups: [sudo]
  - id: sshd-dropin
    notify: sshd-service:reload
    template:
      path: /etc/ssh/sshd_config.d/00-gofig.conf
      source: 00-gofig.conf.tmpl # resolves in roles/sshd/ first, then repo root (e.g. secrets/...)
      mode: "0644"
      owner: root
      group: root
  - id: sshd-service
    service:
      name: ssh
      validate: sshd -t
```

### Resource types & dependencies

Native resource types: `user`, `dir`, `file` (raw static, inline, `decrypt: age`, `link:` symlink, or `state: absent`), `template` (Go `text/template`), `cron`, `remote_file` (with optional SHA-256 verification and archive extraction), `package` (alias `pkg`), `github_release`, `service`, `docker_service` (alias `compose`), `exec`, `homeassistant`, and `synowebapi`.

Every resource supports top-level `before:`, `after:`, and `notify:` (each accepts a single string or a list). Resources run in default phase order (`users` → `dirs` → `files` → `packages` → `services` → `exec`) with `before:`/`after:` overriding phases; `notify:` triggers a `service` (`reload`/`restart`), `docker_service` (`up`/`recreate`/`restart`), or `exec` once at the end of a run when the notifying resource changes.

When `defaults:` is defined, unmapped hosts converge using `defaults` (`{{.Host}}`
is the host's hostname) and mapped hosts inherit `defaults` merged with their
host-specific `roles` and `vars`. Without `defaults:`, unmapped hosts resolve to
zero resources and exit cleanly.

Variable precedence (lowest to highest): `role.yaml` `vars` < `defaults.vars` <
`host.vars` < per-role `vars` under `host.roles`.

`when:` accepts `role:name`, `var:key`, and their `!` negations. Templates can
use `{{.Host}}`, `{{.Roles}}`, and `{{.Vars.key}}`.

### Encrypted secrets (`age`)

`gofig init` generates a dedicated post-quantum hybrid age key at `/etc/gofig/age.key`
(`0600`) and prints its `age1...` public key. Encrypt secret files on your
workstation to both your own `age` public key and the target host's key:

```sh
age -r <your-age-pubkey> -r <host-age-pubkey> -o secrets/app.env.age app.env
```

Reference the encrypted file in `gofig.yaml` with `decrypt: age`:

```yaml
- id: app-env
  file:
    path: /srv/app/.env
    source: secrets/app.env.age
    decrypt: age
    mode: "0600"
    owner: root
    group: root
```

`decrypt: age` files are decrypted in memory and are not run through templates.
They are treated as `sensitive: true`, which you can also set on any other file.
Sensitive files show a redacted diff with `--diff` / `--verbose`. Before
overwriting one, gofig still backs up the previous version to
`/var/lib/gofig/bucket`, which is root-only (`0700`, entries `0600`), the same
protection the live file has, so `gofig revert` works for secrets too.

## Filebucket

Every file gofig changes is first copied to a content-addressed bucket at
`/var/lib/gofig/bucket` (0700, root-only). Metadata includes path, mode, uid,
gid, timestamp, and run ID. Use `gofig history` and `gofig revert` to undo a bad
change without touching git.

## Backups

Roles, `hosts/<name>.yaml`, and `gofig.yaml` `defaults:` can declare a `backup:`
section (merged in order: `defaults` < roles < host) with the same `vars`,
`when:`, and Go template rendering as `resources:`. Each target runs in
isolation so one failure does not discard other archives; old dated directories
are pruned only on full success.

```yaml
backup:
  dest: "{{.Vars.backup_dir}}/{{.Host}}"
  mount_point: "{{.Vars.backup_dir}}"
  keep_days: "{{.Vars.backup_keep_days}}"
  schedule: "15 4 * * *"
  sqlite_timeout: 30s
  retry_attempts: 3
  retry_delay: 10s
  targets:
    - name: immich
      archive: immich-db.sql.gz
      optional: true
      docker_postgres:
        container: immich-postgres
    - name: homeassistant
      archive: homeassistant-config.tar.gz
      optional: true
      dir: /srv/homeassistant/config
      sqlite:
        - /srv/homeassistant/config/home-assistant_v2.db
      excludes:
        - gofig/bucket
        - tts
    - name: host-state
      archive: host-state.tar.gz
      optional: true
      paths:
        - /etc/gofig
```

Run `gofig backup` to preview targets and pending pruning, `gofig backup -u` to
write archives, or `gofig backup -u --target homeassistant` to re-run a single
target. Pass `--backup-config <path>` to load a standalone YAML spec instead of
the config repo.

## Development

```sh
go test -race -cover ./...
go vet ./...
task build
```

Releases are built by GitHub Actions with goreleaser on `v*` tags.

## License

BSD 2-Clause. See [LICENSE](LICENSE).
