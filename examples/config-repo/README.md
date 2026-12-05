# Example gofig config repository

Copy this directory into a private git repository to manage your hosts with `gofig`.

## Layout

- `gofig.yaml` — host identity map, host profiles, roles, and resources.
- `files/` — Go templates rendered with `.Host`, `.Roles`, and `.Vars`.
- `host/` — systemd service and timer units for periodic reconciliation.

## Bootstrapping a host

1. Install `gofig` on the host and run:
   ```sh
   sudo gofig init -u -r git@github.com:<org>/<config-repo>.git
   ```
   `gofig init` creates `/etc/gofig` (`0700`), generates `/etc/gofig/deploy_key`
   and `/etc/gofig/identity`, initializes `/etc/gofig/config` with `origin`, and
   prints the public key, host UUID, and GitHub deploy keys URL.
2. Add the printed public key to the private repo's **Settings → Deploy keys**
   (read-only).
3. Add the printed host UUID under `identity:` in `gofig.yaml` and push.
4. Preview and apply on the host:
   ```sh
   sudo gofig sync --diff --plan
   sudo gofig sync -u
   sudo gofig run
   sudo gofig run -u
   ```
5. Optionally install `host/gofig-reconcile.service` and `host/gofig-reconcile.timer`
   into `/etc/systemd/system/` and enable the timer with
   `sudo systemctl enable --now gofig-reconcile.timer`.
