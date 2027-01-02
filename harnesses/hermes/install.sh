#!/bin/sh
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

# Run only in the disposable Python stage. Only fetch has network access.
set -eu
commit=a6a705983d77be85fa50121eb5f7768f4f6c321d
source_hash=eb18b541bca1e2d770fdfba217aa4dff64ada7cb783e058952cb822010ed12a6
case "$1" in
fetch)
    if [ -s /run/secrets/ezbx_extra_ca ]; then
        cat /etc/ssl/certs/ca-certificates.crt /run/secrets/ezbx_extra_ca > /tmp/certs/ca.pem
        export SSL_CERT_FILE=/tmp/certs/ca.pem PIP_CERT=/tmp/certs/ca.pem
    fi
    python -c '
import sys, time, urllib.error, urllib.request
url = sys.argv[1]
for attempt in range(4):
    try:
        with urllib.request.urlopen(url, timeout=60) as resp, open("src.tgz", "wb") as out:
            out.write(resp.read())
        break
    except urllib.error.HTTPError as err:
        if err.code not in (429, 500, 502, 503, 504) or attempt == 3:
            raise
        delay = 2 ** (attempt + 1)
        print(f"fetch returned HTTP {err.code}, retrying in {delay}s", file=sys.stderr)
        time.sleep(delay)
    except urllib.error.URLError as err:
        if attempt == 3:
            raise
        delay = 2 ** (attempt + 1)
        print(f"fetch failed ({err.reason}), retrying in {delay}s", file=sys.stderr)
        time.sleep(delay)
' "https://codeload.github.com/NousResearch/hermes-agent/tar.gz/$commit"
    echo "$source_hash  src.tgz" | sha256sum -c -
    cat > build.lock <<'EOF'
packaging==26.4 --hash=sha256:81383611a09c1bc0b08b76e0fd5829d7c6824c65b27a6aee339da133f4233ea2
setuptools==84.2.1 --hash=sha256:ca140b45d5325a9478f880e351484f62fef15f336462e449ca0c03c873d589c2
wheel==0.48.0 --hash=sha256:3217dcc807155e45db462d7ef2431f5ddda0d7273b700d05a67b271ceb1287ab
EOF
    grep -v '^hermes-agent==' requirements.lock > deps.lock
    if [ "${HERMES_DISCORD:-0}" = "1" ] && [ -f requirements-discord.lock ]; then
        cat requirements-discord.lock >> deps.lock
    fi
    for group in build deps; do
        python -m pip download --only-binary=:all: --no-deps --require-hashes -d "$group" -r "$group.lock"
    done
    ;;
build)
    python -m pip install --no-index --find-links build --require-hashes --only-binary=:all: -r build.lock
    mkdir src
    tar xf src.tgz -C src --strip-components=1
    # Upstream permits non-editable wheels via its Nix packaging switch.
    export SOURCE_DATE_EPOCH=1700000000 PYTHONHASHSEED=0 HERMES_NIX_BUILD=1
    python -m pip wheel --no-index --no-build-isolation --no-deps -w deps ./src
    ;;
install)
    mkdir -p output/bin
    cp -R /usr/local output/python
    python -m pip install --no-index --find-links deps --only-binary=:all: --require-hashes \
        --ignore-installed --no-compile --target output/packages -r requirements.lock
    if [ "${HERMES_DISCORD:-0}" = "1" ] && [ -f requirements-discord.lock ]; then
        python -m pip install --no-index --find-links deps --only-binary=:all: --require-hashes \
            --no-deps --no-compile --target output/packages -r requirements-discord.lock
    fi
    echo docker > output/packages/.install_method
    test -f output/packages/hermes_cli/main.py
    cat > output/bin/hermes <<'EOF'
#!/bin/sh
self=$(readlink -f "$0")
root=$(CDPATH= cd -- "$(dirname -- "$self")/.." && pwd)
PYTHONPATH="$root/packages" exec "$root/python/bin/python3" -m hermes_cli.main "$@"
EOF
    chmod 0755 output/bin/hermes
    ;;
*) exit 2 ;;
esac
