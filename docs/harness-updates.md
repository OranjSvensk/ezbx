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

The **Harness refresh** GitHub workflow runs daily and on demand. It always
keeps its registry report; when it can prepare npm or Antigravity CLI (`agy`)
candidates, the artifact also has `review.patch`, `advisories.json`, and
`audit-summary.md`. Candidate jobs pull, build, and smoke-test the changed
harnesses in disposable Linux Docker on amd64 and arm64 (`agy` builds on amd64
only). After the smoke tests pass:

- **Routine updates** pause at the `harness-pins-publish` GitHub Environment so
  a reviewer can audit the diff before releasing the Ed25519 signing key to
  publish `harness-pins.json` and `harness-pins.json.sig`.
- **Mandatory security fixes** (`high` or `critical` OSV advisories resolved by
  the staged update, or manual `force_security_fast_track`) run in
  `publish-security-pins` using the separate `harness-pins-security-auto`
  environment (no required reviewers) so security fixes publish immediately
  after passing smoke tests. Locally, `ezbx up` blocks starting any box below a
  cached signed mandatory security floor, and `ezbx harness update --bundled`
  refuses to downgrade below it.

It does not push repository commits, release CLI binaries, or replace a local
image.

The npm stage resolves newer stable pins in a fresh directory with lifecycle
scripts disabled and no user npm config. It preserves runtime pins (such as
the oh-my-pi Bun runtime), requires exact Linux architecture package pins
where applicable, and requires HTTPS npm registry URLs and package integrity
hashes in the resulting lock. Antigravity CLI (`agy`) pins live in
`harnesses/agy/release.json` (version, Google Cloud Storage tarball URL, and
SHA-512), and `stage-harness-updates.py` validates those fields without
modifying `install.sh`. The lock must be reviewed even if the workflow is
green. Hermes updates are reported against the upstream GitHub release tag.
The source commit and wheel hashes need separate review.

To set up the signed pins feed once for a fork or release repository:

```sh
go run ./tools/pinsign keygen
```

Embed the printed public key as `DefaultFeedPublicKey` in
`internal/pins/feed.go` (or pass `EZBX_PINS_PUBKEY` / the `HARNESS_PINS_PUBKEY`
GitHub variable during testing). In GitHub repository Settings -> Environments:

- Create `harness-pins-publish`, enable **Required reviewers**, and store the
  private seed as the environment secret `HARNESS_PINS_SIGNING_KEY`.
- Create `harness-pins-security-auto` with **no Required reviewers** and store
  the same `HARNESS_PINS_SIGNING_KEY` secret for automated high/critical
  security fast-tracks.

Never commit the private seed to the repository.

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

`ezbx harness update --box NAME` supports three pin modes without replacing
any embedded install script or manifest:

- **Bundled (default or `--bundled`):** builds or reuses images using the
  versions embedded in your `ezbx` executable. `--bundled` clears any per-box
  pin overrides first; the default mode automatically prunes overrides that
  are older than or equal to the bundled versions.
- **Verified feed (`--feed`):** downloads the audited, Ed25519-signed
  `harness-pins.json` bundle from the `harness-pins` GitHub Release (or
  `EZBX_PINS_FEED_URL`), checks the signature, file SHA-256 digests, and
  anti-rollback timestamp, stores only allowlisted data files in that box's
  state folder, and builds. Fails closed when no public key is configured.
- **Latest on host (`--latest`):** resolves the newest stable upstream
  versions directly from npm or Google's Antigravity CLI manifest on the host
  before building. It keeps `--ignore-scripts`, HTTPS registry checks, and
  integrity hashes, and skips `hermes` (which needs a verified wheel build).

All three modes use the same image build as `ezbx build --box NAME`, leave
the workspace, configuration, and running containers alone, and roll back the
box's previous pin overrides if the build fails. Use `ezbx down --box NAME`
and `ezbx up --box NAME` when ready to switch. Registry results from
`harness updates` never supply executable inputs.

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
