<!--
Copyright (c) 2026 Ryan Ven
SPDX-License-Identifier: Apache-2.0
-->

# Harness updates

```sh
ezbx harness updates
ezbx harness updates hermes codex --json
```

The check uses only the package names in ezbx's verified harness catalog.
It compares exact stable versions from npm or GitHub against the embedded
pins. It does not install packages, write configuration, need Docker, or
start a box. A registry failure is reported instead of being treated as
"up to date." The installed box version may differ from an embedded pin;
don't use this report to identify what's running inside a box.

## Automatic checks, reviewed upgrades

The **Harness refresh** GitHub workflow runs weekly and on demand. It always
keeps its registry report; when it can prepare npm candidates, the artifact
also has `review.patch`. Candidate jobs pull, build, and smoke-test the changed
harnesses in disposable Linux Docker on amd64 and arm64. The workflow has read-only repository permissions.
It does not push changes, release binaries, or replace a local image.

The npm stage resolves newer stable pins in a fresh directory with lifecycle
scripts disabled and no user npm config. It preserves runtime pins (such as
the oh-my-pi Bun runtime), requires exact Linux architecture package pins
where applicable, and requires HTTPS npm registry URLs and package integrity
hashes in the resulting lock. The lock must be reviewed even if the workflow
is green. Hermes updates are reported against the upstream GitHub release tag.
The source commit and wheel hashes need separate review.

To reproduce in a clean **development checkout** (not a running box):

```sh
go run ./cmd/ezbx harness updates --json > /tmp/ezbx-harness-versions.json
python3 scripts/stage-harness-updates.py --report /tmp/ezbx-harness-versions.json
go test ./internal/images -run '^TestLockFile$' -update
git diff --check
go test ./...
```

Review every candidate and run the existing harness pilot on amd64 and
arm64. For Hermes certification also verify real structured streaming
through the local model gateway in a dedicated Testing Center. Only after
verification should a maintainer update the manifest's `verified.version`,
date and notes and clear `verified.reverify`. The release workflow refuses a
candidate whose exact install pin does not match its verification record.

## Prepare a box update

After installing a tested ezbx release, run `ezbx harness update --box NAME`.
It builds or reuses the images for all the box's selected harnesses with
that release's embedded pins. It uses the same build as `ezbx build --box NAME`.
It leaves the workspace, configuration and running containers alone. Use
`ezbx down --box NAME` and `ezbx up --box NAME` when ready to switch.
Registry results from `harness updates` never supply executable inputs.

## Hermes packaging

The annotated [v1.0.8 tag](https://github.com/NousResearch/hermes-agent/releases/tag/v1.0.8)
peels to `a6a705983d77be85fa50121eb5f7768f4f6c321d`. The wheel's METADATA
says `hermes-agent 1.0.6`. Keep these values separate. For a refresh, check
`git ls-remote https://github.com/NousResearch/hermes-agent.git 'refs/tags/v1.0.8*'`,
review the pinned commit and hash its codeload archive before changing the
installer. The upstream setup script rejects ordinary wheel builds. This
integration opts into its Nix packaging path with `HERMES_NIX_BUILD=1`.
Upstream does not support a general wheel distribution.

The Python 3.14.11 Bookworm image index is pinned in the Dockerfile.
BuildKit runs the source build offline with a fixed epoch and hash seed.
Reproduce with `docker build -f docker/box.Dockerfile --target hermes --progress plain .`.
Check the wheel's SHA-256 and metadata before replacing the lock. Resolve
the local wheel with `pip download --only-binary=:all:` in that Python
image on each Linux architecture. Record the exact versions and hashes
of the wheel and its dependencies, then test the resulting lock on both.
The installer uses a clean stage, no index, hash checking and no network.
The shared Python tool stays on its Debian version.

Run `python scripts/test-runtime-events.py --harness hermes` with Docker.
The pilot uses a temporary network-off box and a fake upstream behind the
gateway. It checks chat flags, an init record, multiple text chunks and a successful
result. The initial session ID is empty until the result arrives.
Keep real-model verification separate from the fake-engine pilot.
