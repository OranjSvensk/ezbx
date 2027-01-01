<!--
Copyright (c) 2026 Ryan Ven
SPDX-License-Identifier: Apache-2.0
-->

# `ezbx admin shell`, `ezbx reset` and `ezbx destroy`

Three commands for the human, never the agent.

```text
ezbx admin shell [--net] [-- COMMAND...]     a root shell beside the box
ezbx reset [--rebuild] [--restore ID] [--yes] [--no-doctor]
ezbx reset --list                            the backups reset has made
ezbx destroy [--box NAME] [--remove-config] [--images|--keep-images]
             [--containers-only|--home-only|--builds-only] [--plan | --yes [--plan-id ID]] [--json]
                                             remove box resources (never the workspace)
ezbx box list [--config FILE] [--json]       list configured and ezbx-labeled boxes
ezbx box inspect [--box NAME] [--versions] [--json]
                                             inspect resources, storage and harness versions
```

## Decisions

Decided before the code was written (design decisions 16 and 17).

| Question | Decision |
|---|---|
| What the admin container gets | The box image, run as root with Docker's normal capabilities (so apt and chown work), never `--privileged`, no Docker socket. The same workspace (`/workspace`) and agent home (`/home/agent`) as the box, so paths match. Its own home is `/root`, so nothing the agent left in its home (a `.bashrc`, say) runs as root. Removed when it exits; the box keeps running. One at a time per box. |
| The admin shell's network | None by default. `--net` connects it to the gateway's outside network, for downloads: the internet, not the box's network switch. |
| What lasts | Changes in `/workspace` and the agent's home last; everything else is gone at exit, and the shell says so when it starts. Programs for the agent come from `tools` in `ezbx.toml` and `ezbx build`, not from the admin shell, so images stay pinned and named by their inputs. `-- COMMAND` runs one command instead of bash. |
| What `destroy` removes | The box's containers (and an open admin shell), its networks, the agent's home volume, the box's state folder (admin token, logs, approved hosts, all snapshots, backups), ezbx's images and `images.json`. Never the workspace. `ezbx.toml` is kept unless `--remove-config` is given. Images another container uses (another box) are kept, and so are base images that aren't ezbx's (`node`, `golang`). |
| How `destroy` confirms | It lists everything first, with sizes and the number of snapshots and backups, then asks you to type the box name. `--yes` skips that, but refuses while a session runs. |
| What `reset` does | A fresh agent home and fresh containers with the same settings: the containers, networks and home volume are removed, then `ezbx up` runs again. Kept: the workspace, snapshots, approved hosts, config and images. `--rebuild` also builds both images again without Docker's cache. |
| `reset`'s backup | Before anything changes: `ezbx.toml`, `approved-hosts` and the home volume as `home.tar`, in `state\<box>\backups\<time>\`. If any part fails, nothing is changed. The tar is read back in full and must end with tar's end marker, so a copy cut off anywhere is caught. The newest 5 backups are kept. `--restore ID` puts a backup's `home.tar` into the fresh home volume, so a reset can be undone. It asks first, and refuses while a session or an admin shell runs. |

`destroy --config` was the first name for removing `ezbx.toml` too; it became `--remove-config`, because every command already uses `--config FILE` to mean "this config file".

## How it works

- **Admin shell.** `docker run --rm` with the box's labels plus `ezbx.role=admin`, named `ezbx-<box>-admin`, `--user 0:0`, `no-new-privileges`, a process limit of 512, `HOME=/root`, and `--network none` (or the outside network with `--net`). The home volume must already exist and be ezbx's, because `docker run` would otherwise quietly make an unlabelled one; `ezbx up` makes it.
- **Backup and restore of the home** use a throwaway container from the box image with no network: `tar --numeric-owner -C /home/agent -cf - .` from a read-only mount, and `tar --numeric-owner -xpf -` into the new volume, so owners and modes come back exactly. The stream goes straight to and from the file, never through memory.
- **What is "running"** for `reset` and `destroy`: anything in the box besides its own idle process (as for `rewind`), or an open admin shell.
- **Destroy's state folder** is removed only after checking that it lies inside the state root and doesn't hold or sit inside the workspace.
- **Event receipt**: after a successful destroy, the host event journal keeps only a `box.destroyed` record for up to 24 hours of replay. See the [runtime contract](runtime-contract.md).

## Limits

- Closing a terminal window doesn't always end the admin shell in it, and its container then stays, so a new `ezbx admin shell` (and `reset`, `destroy`) says one is open. The message gives the way out: `docker stop ezbx-<box>-admin` (the container is removed when it stops), or `docker rm` for one that is left over but not running.

- An admin shell with `--net` reaches the whole internet; the box's network switch doesn't apply to it.
- `destroy` removes only its box's images that no other box in `ezbx.toml` needs and no container uses (design decision 27). Older builds and images of boxes no longer in `ezbx.toml` stay until `ezbx build --prune` or `ezbx destroy --images`, which removes every ezbx image no container uses, as 0.3 did. `--remove-config` takes only the box's section out of `ezbx.toml` when other boxes stay.
- With `--plan --json`, `destroy` previews the exact removal list, categories, kept images, busy sessions, `before` summary, and a `planId` bound to the box name, scope, exact resource list, and image IDs. Repeating the same command with `--yes --plan-id ID` refuses to delete anything if the resource set changed. Run `ezbx destroy --box NAME --containers-only --plan --json` to preview removing just the containers and networks. This keeps the home volume, state, configuration and images. `--home-only` removes only the stopped box's home volume, `--builds-only` removes only eligible box images, and `--keep-images` preserves images during removal. Every container, network, and volume check verifies both `ezbx.managed=true` and `ezbx.box=NAME`.
- No global Docker build cache prune is performed; `ezbx box inspect` reports build cache usage read-only.
- A backup holds the agent's home, the config and the approved hosts, not the snapshots (they stay where they are) or the images (they can be built again).
