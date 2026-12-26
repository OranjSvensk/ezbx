<!--
Copyright (c) 2026 Ryan Ven
SPDX-License-Identifier: Apache-2.0
-->

# Contributing to ezbx

Thanks for wanting to help. I work on ezbx alongside a job, so a review can take a few days; I'll get to every pull request.

## Before you start

- **Small fixes** (a typo, a docs correction, an obvious bug with a test that shows it): open a pull request directly.
- **Anything bigger**: open an issue first. Describe the problem and how you'd solve it, and wait until we've agreed on the approach before writing code. That way nobody spends an evening on a change that can't be merged.
- **Scope before `1.0.0`**: the runtime, platform support, and reliability for the seven harnesses ezbx has. New built-in harnesses and custom harnesses come after `1.0.0` ([design.md](docs/design.md), section 12).
- **Security problems** never go in a public issue. See [SECURITY.md](SECURITY.md).

Be kind and assume good intent, in issues and in reviews alike.

## Setting up

You need Go 1.27 or later. To run the Docker acceptance test you also need Docker (Docker Desktop on Windows, or native Docker Engine on Linux) and Python 3.

```text
git clone https://github.com/OranjSvensk/ezbx
cd ezbx
git config core.hooksPath .githooks   # runs the privacy scan before every commit
go build ./cmd/ezbx
```

## Checks

Run these before you open a pull request; CI runs them too.

```text
gofmt -l .                        # prints nothing
go vet ./...
go test -race ./...
sh scripts/privacy-scan-test.sh
sh scripts/privacy-scan.sh --all
sh scripts/dco-check-test.sh
```

For a change to the images, the harnesses, the gateway or a box's lifecycle, also run the acceptance test for at least one harness:

```text
python3 scripts/test-runtime-events.py --harness pi
```

It builds the pinned images and runs a box against ezbx's fake model server. The full Linux pilot (every harness, Ubuntu `amd64` and `arm64`) runs on `main`, and I run it for pull requests that need it.

## What ezbx holds to

- **No third-party Go modules.** ezbx uses only Go's standard library; `go.mod` has no `require` lines.
- **Everything pinned.** Base images by digest, harness installs by lockfile hash. After changing a harness or a tool, regenerate `ezbx.lock` with `go test ./internal/images -run TestLockFile -update`. See [build.md](docs/build.md).
- **Nothing private in the repository.** No keys, tokens, `.env` files, personal paths or real email addresses, in files or in commits. The privacy scan enforces this, including on every commit's author.
- **The safety model stays intact.** Read the [threat model](docs/threat-model.md) before touching isolation, the gateway or the network modes, and say in your pull request how the change keeps it.
- **The runtime contract is stable through `1.x`.** No breaking changes to commands, flags, JSON fields, error codes or events ([runtime-contract.md](docs/runtime-contract.md), section 5). A test keeps its error table and features in step with the code.
- **Tests with every change.** For a bug, include a test that fails without the fix.
- **Docs change with the code.** Messages are plain English and say what to do next.

## Commits

- **Style**: one short line in plain past tense, saying what changed: `Fixed the board route's Host header`, `Added an arm64 job to the pilot`. No `feat:` or `fix:` prefixes.
- **Email**: commit with your GitHub no-reply address (`ID+USERNAME@users.noreply.github.com`, from GitHub's email settings), or the privacy scan will refuse your pull request. Set it for this repository with `git config user.email`.
- **Sign-off**: every commit needs a `Signed-off-by:` line with your name and that same email, as `git commit -s` adds. It's your statement under the [Developer Certificate of Origin](https://developercertificate.org/) that you wrote the change, or otherwise have the right to submit it under ezbx's Apache License 2.0. The DCO check refuses a pull request with an unsigned commit. To sign off commits you've already made: `git rebase --signoff origin/main`, then `git push --force-with-lease`.

## Pull requests

- One change per pull request, with the template filled in and the issue linked.
- It merges when all checks pass (Go, Privacy scan, DCO, and the Linux pilot for runtime changes) and I've approved it.
- Pull requests are squash-merged, and the title becomes the commit message, so write the title in the commit style above.
- I may push small fixes to your branch, or ask for changes. If a pull request goes quiet for a few weeks, I may close it; reopening is always fine.
