# Harness updates

```sh
ezbx harness updates
ezbx harness updates hermes codex --json
```

The check uses only the package names in ezbx's verified harness catalog.
It compares exact stable versions from npm or PyPI against the embedded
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
is green. A wheel update is reported but is not staged as npm: Hermes keeps
its existing binary-only PyPI lock and requires explicit verification for
Python 3.11 on Linux amd64 and arm64. The GitHub Hermes CLI release stream is
separate from the PyPI distribution ezbx actually installs.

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

After a tested ezbx release is installed, `ezbx build --box NAME` prepares
that box's new pinned image. Change from the old image with `ezbx down --box
NAME` and `ezbx up --box NAME` when you're ready. This separates finding an
update from switching a trusted environment to it.
