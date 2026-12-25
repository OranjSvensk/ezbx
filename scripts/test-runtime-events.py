# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

"""Run the Docker runtime acceptance test with ezbx's fake engine."""

import argparse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from ipaddress import IPv4Address
import json
import os
from pathlib import Path
import queue
import socket
import subprocess
import sys
import tempfile
import threading
import time
from datetime import datetime, timezone
from uuid import uuid4


ROOT = Path(__file__).resolve().parents[1]
FAKE_REPLY = "Hello from the fake engine."
CHAT_COMPLETIONS = "/v1/chat/completions"
HARNESS_SMOKES = {
    "pi": (["pi", "-p"], CHAT_COMPLETIONS),
    "opencode": (["opencode", "run"], CHAT_COMPLETIONS),
    "omp": (["omp", "-p"], CHAT_COMPLETIONS),
    "codex": (["codex", "exec", "--skip-git-repo-check"], "/v1/responses"),
    "claude": (["claude", "-p"], "/v1/messages"),
    "hermes": (["hermes", "chat", "-q"], CHAT_COMPLETIONS),
    "openclaw": (["openclaw", "agent", "exec"], CHAT_COMPLETIONS),
}


def run(args, env=None, expected=0, capture=True, cwd=None):
    result = subprocess.run(
        args, cwd=cwd, env=env, capture_output=capture, text=True,
        encoding="utf-8", timeout=600,
    )
    if result.returncode != expected:
        raise RuntimeError(
            f"{args[:4]}: exit {result.returncode}, expected {expected}\n"
            f"{result.stdout or ''}{result.stderr or ''}"
        )
    return result.stdout


def check(condition, message):
    if not condition:
        raise AssertionError(message)


def image_tags():
    return {
        tag for tag in run(["docker", "image", "ls", "--format", "{{.Repository}}:{{.Tag}}"]).splitlines()
        if tag.startswith(("ezbx-box:", "ezbx-gateway:"))
    }


def engine_address():
    if sys.platform == "win32":
        return "127.0.0.1"
    info = run(["docker", "info", "--format", "{{.OperatingSystem}}"]).strip()
    check("Docker Desktop" not in info, "the Linux test needs native Docker Engine")
    bridge = json.loads(run(["docker", "network", "inspect", "bridge"]))[0]
    addresses = [IPv4Address(item["Gateway"]) for item in bridge["IPAM"]["Config"]
                 if item.get("Gateway") and ":" not in item["Gateway"]]
    check(len(addresses) == 1, "the default Docker bridge must have one IPv4 gateway")
    return str(addresses[0])


def test_workspace(path):
    if sys.platform == "linux" and os.geteuid() != 1000:
        # Share only this fixture with the agent inside the container.
        # The containing temporary folder remains private to the runner.
        path.mkdir(mode=0o700)
        path.chmod(0o707)
    return path


class EventStream:
    def __init__(self, args, env):
        self.process = subprocess.Popen(
            args, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
            text=True, encoding="utf-8",
        )
        self.lines = queue.Queue()
        self.reader = threading.Thread(target=self.read, daemon=True)
        self.reader.start()

    def read(self):
        for line in self.process.stdout:
            self.lines.put(line)
        self.lines.put(None)

    def expect(self, event, box, match=None):
        deadline = time.monotonic() + 15
        while True:
            line = self.lines.get(timeout=max(0, deadline - time.monotonic()))
            if line is None:
                code = self.process.wait(timeout=5)
                raise AssertionError(
                    f"event stream exited {code} before {event}: {self.process.stderr.read().strip()}"
                )
            record = json.loads(line)
            matches = record["event"] == event and record["box"] == box
            if match is None:
                check(matches, f"unexpected event: {record}")
                return record
            if matches and match(record["data"]):
                return record

    def close(self):
        if self.process.poll() is None:
            self.process.terminate()
        self.process.wait(timeout=10)
        self.reader.join(timeout=10)
        self.process.stdout.close()
        self.process.stderr.close()


class BoardFixture:
    def __init__(self, address, env):
        names = ["EZBX_RUNTIME_BOARD_A", "EZBX_RUNTIME_BOARD_B"]
        self.requests = queue.Queue()
        identities = {}
        for index, name in enumerate(names):
            env[name] = uuid4().hex
            identities["Bearer " + env[name]] = index
        calls = self.requests

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def handle_mcp(self):
                values = self.headers.get_all("Authorization") or []
                agent = identities.get(values[0]) if len(values) == 1 else None
                calls.put((self.command, self.path, agent))
                authority = f"127.0.0.1:{self.server.server_address[1]}"
                if agent is None or self.path != "/mcp" or self.headers.get("Host") != authority:
                    self.send_error(403)
                    return
                if self.command == "POST":
                    self.rfile.read(int(self.headers["Content-Length"]))
                    body = json.dumps({"agent": agent}).encode()
                    self.send_response(200)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Mcp-Session-Id", "fixture-session")
                elif self.command == "GET":
                    body = b"data: fixture\n\n"
                    self.send_response(200)
                    self.send_header("Content-Type", "text/event-stream")
                else:
                    body = b""
                    self.send_response(204)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            do_GET = do_POST = do_DELETE = handle_mcp

        self.server = ThreadingHTTPServer((address, 0), Handler)
        self.worker = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.worker.start()
        board_host = "host.docker.internal" if sys.platform == "win32" else address
        url = f"http://{board_host}:{self.server.server_address[1]}/mcp"
        self.flags = [["--board-url", url, "--board-key-env", name] for name in names]

    def close(self):
        self.server.shutdown()
        self.server.server_close()
        self.worker.join(timeout=5)


def exercise_board(cli, board, name, other, image, stream, activity):
    endpoint = "http://gateway:8001/mcp"
    probe = """
const fs = require('node:fs');
const assert = require('node:assert/strict');
const [url, identity] = process.argv.slice(1);
const headers = {authorization: 'Bearer fixture-forged', 'content-type': 'application/json'};
(async () => {
  assert(!fs.existsSync('/run/ezbx/board-key'));
  const post = await fetch(url, {method: 'POST', headers, body: '{"fixture":"board-body-marker"}'});
  assert.equal(post.status, 200);
  assert.equal((await post.json()).agent, Number(identity));
  assert.equal(post.headers.get('mcp-session-id'), 'fixture-session');
  const get = await fetch(url, {headers: {'mcp-session-id': 'fixture-session'}});
  assert.equal(get.status, 200);
  assert.equal(await get.text(), 'data: fixture\\n\\n');
  assert.equal((await fetch(url, {method: 'DELETE'})).status, 204);
  assert.equal((await fetch(url + '/other')).status, 404);
  assert.equal((await fetch(url, {method: 'HEAD'})).status, 405);
})().catch(e => { console.error(e); process.exitCode = 1; });
"""
    def read_result(box, *args):
        output = json.loads(cli("exec", "--box", box, "--json", "--", "node", "-e", *args))
        check(output["data"]["exitCode"] == 0, output["data"]["stderr"])

    try:
        second = json.loads(cli("start", "--box", other, "--json"))["data"]
        check(second["boardRoute"]["endpoint"] == endpoint, "second board endpoint missing")
        for index, box in enumerate((name, other)):
            read_result(box, probe, endpoint, str(index))
            for method in ("POST", "GET", "DELETE"):
                check(board.requests.get(timeout=5) == (method, "/mcp", index), "unexpected board request identity")
        stream.expect("exec.started", name)
        stream.expect("exec.exited", name)
        request = activity.expect("gateway.board_request", name,
                                  lambda data: data["method"] == "POST" and data["status"] == 200)
        check(set(request["data"]) == {"requestId", "method", "status", "durationMs"}, "board event leaked metadata")

        # A peer on the gateway's outside network must not inherit the box identity.
        outside_net = f"ezbx-{name}-outside"
        gateway = f"ezbx-{name}-gateway"
        details = json.loads(run(["docker", "container", "inspect", gateway]))[0]
        outside_ip = details["NetworkSettings"]["Networks"][outside_net]["IPAddress"]
        run(["docker", "run", "--rm", "--pull=never", "--network", outside_net, "--entrypoint", "node", image,
             "-e", """
fetch('http://' + process.argv[1] + ':8001/mcp', {signal: AbortSignal.timeout(2000)})
  .then(() => { process.exitCode = 1; }, () => {});
""", outside_ip])

        cli("net", "airgap", "--box", name)
        stream.expect("net.changed", name)
        state = json.loads(cli("status", "--box", name, "--json"))["data"]
        check(state["boardRoute"]["state"] == "blocked_airgap", "airgap did not block the board route")
        read_result(name, """
(async () => {
  const reply = await fetch(process.argv[1]);
  if (reply.status !== 403 || (await reply.json()).error.code !== 'network_airgap') process.exitCode = 1;
})().catch(() => { process.exitCode = 1; });
""", endpoint)
        stream.expect("exec.started", name)
        stream.expect("exec.exited", name)
        check(board.requests.empty(), "a refused or airgap board request reached the host")
        cli("net", "off", "--box", name)
        stream.expect("net.changed", name)
    finally:
        cli("stop", "--box", other)


def exercise_gateway_consumer(ezbx, env, name, result, stream, activity, request, blocked):
    command = [ezbx, "events", "--jsonl", "--gateway", "--box", name, "--since"]
    seen = {request["id"]}
    reconnect = EventStream([*command, request["ts"]], env)
    try:
        replayed = [
            reconnect.expect("gateway.request", name, lambda data: data["requestId"] == request["data"]["requestId"]),
            reconnect.expect("gateway.blocked_host", name, lambda data: data["requestId"] == blocked["data"]["requestId"]),
        ]
        check(replayed == [request, blocked], "gateway replay did not include the reconnect boundary")
        check([event for event in replayed if event["id"] not in seen] == [blocked],
              "consumer did not deduplicate the reconnect boundary by ID")
    finally:
        reconnect.close()

    def send_requests(count):
        probe = """
(async () => {
  const ids = [];
  for (let i = 0; i < Number(process.argv[1]); i++) {
    const response = await fetch('http://gateway:8000/v1/models');
    if (!response.ok) throw new Error('model list returned ' + response.status);
    await response.json();
    ids.push(response.headers.get('x-ezbx-request-id'));
  }
  console.log(JSON.stringify(ids));
})().catch(error => { console.error(error); process.exitCode = 1; });
"""
        reply = result("exec", "--", "node", "-e", probe, str(count))
        check(reply["data"]["exitCode"] == 0, "model requests failed: " + reply["data"]["stderr"])
        stream.expect("exec.started", name)
        stream.expect("exec.exited", name)
        ids = set(json.loads(reply["data"]["stdout"]))
        check(len(ids) == count and None not in ids, "model responses need distinct request IDs")
        return ids

    # Exceed the journal's 256-record limit without making the live reader fall behind.
    for _ in range(4):
        ids = send_requests(65)
        while ids:
            latest = activity.expect("gateway.request", name, lambda data: data["requestId"] in ids)
            ids.remove(latest["data"]["requestId"])

    gap = subprocess.run(
        [*command, request["ts"]], env=env, capture_output=True, text=True,
        encoding="utf-8", timeout=15,
    )
    check(gap.returncode == 1 and not gap.stdout and "event history is no longer available" in gap.stderr,
          f"expected an explicit gateway retention gap, got {gap.returncode}: {gap.stdout}{gap.stderr}")
    check(result("status")["data"]["state"] == "running", "consumer could not refresh box state after the gap")

    reconnect = EventStream([*command, latest["ts"]], env)
    try:
        reconnect.expect("gateway.request", name, lambda data: data["requestId"] == latest["data"]["requestId"])
        new_ids = send_requests(1)
        return reconnect.expect("gateway.request", name, lambda data: data["requestId"] in new_ids)
    finally:
        reconnect.close()


def exercise_airgap_start(cli, folder, name, address):
    config = folder / "airgap.toml"

    def offline(command, *args, expected=0):
        return cli(command, "--config", config, "--box", name, *args, expected=expected)

    def model_reply():
        probe = ("fetch('http://gateway:8000/v1/models').then(async res => "
                 "console.log(JSON.stringify([res.status, (await res.json()).error.code])))")
        result = json.loads(offline("exec", "--json", "--", "node", "-e", probe))
        check(result["ok"] and result["data"]["exitCode"] == 0, "exec failed in the airgap box")
        return json.loads(result["data"]["stdout"])

    offline("create", "--workspace", test_workspace(folder / "offline"), "--harness", "pi",
            "--tools", "none", "--memory", "2g", "--network", "airgap")
    try:
        settings = config.read_text(encoding="utf-8")
        check("log = true" in settings, "expected default gateway logging")
        config.write_text(settings.replace("log = true", "log = false", 1), encoding="utf-8")
        offline("events", "--jsonl", "--gateway", expected=1)
        state = json.loads(offline("start", "--doctor", "--json"))["data"]
        check(state["state"] == "running" and state["networkMode"] == "airgap",
              "engine-free start did not report a running airgap box")
        check(model_reply() == [403, "network_airgap"], "airgap model route did not refuse the request")
        check(not (folder / "home" / "state" / name / "logs" / "gateway-events.json").exists(),
              "gateway wrote events with logging disabled")
        offline("net", "off")
        check(model_reply() == [503, "engine_unconfigured"], "model route without an engine was not unavailable")
        offline("stop", "--json")

        requests = queue.Queue()

        class Decoy(BaseHTTPRequestHandler):
            def do_GET(self):
                requests.put(self.path)
                payload = b'{"data":[{"id":"fake-model"}]}'
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)

            do_POST = do_GET

        with ThreadingHTTPServer((address, 0), Decoy) as server:
            port = server.server_address[1]
            config.write_text(config.read_text(encoding="utf-8").replace(
                "[engine]\n", f"[engine]\nurl = 'http://{address}:{port}'\n", 1
            ), encoding="utf-8")
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                offline("up")
                check(model_reply() == [403, "network_airgap"], "airgap up opened the model route")
                box = f"ezbx-{name}-box"
                run(["docker", "stop", box])
                report = json.loads(offline("doctor", "--json", expected=1))
                checks = {item["name"]: item for item in report["checks"]}
                check(checks[box]["status"] == "fail" and checks[box]["detail"] == "stopped" and
                      checks["inside checks"]["status"] == "skip", "doctor did not diagnose the stopped box")
                offline("down")
                offline("up")
                check(model_reply() == [403, "network_airgap"], "recreated airgap box did not recover")
                check(requests.empty(), "airgap up or its doctor contacted the configured model server")
            finally:
                server.shutdown()
                thread.join(timeout=10)
    finally:
        offline("destroy", "--yes", "--remove-config", "--json")


def exercise(folder, harness, ezbx=None):
    linux = sys.platform == "linux"
    env = {**os.environ, "EZBX_HOME": str(folder / "home"), "EZBX_CONFIG": ""}
    suffix = ".exe" if sys.platform == "win32" else ""
    if ezbx is None:
        ezbx = folder / ("ezbx" + suffix)
        run(["go", "build", "-o", ezbx, "./cmd/ezbx"], cwd=ROOT)
    fake = folder / ("fakeengine" + suffix)
    run(["go", "build", "-o", fake, "./tools/fakeengine"], cwd=ROOT)
    version = json.loads(run([ezbx, "version", "--json"], env))
    check(version["ok"] and version["contractVersion"] == 1, "unsupported runtime contract")
    check({"events-jsonl", "gateway-events-jsonl"} <= set(version["features"]), "missing event features")
    address = engine_address()
    with socket.socket() as listener:
        listener.bind((address, 0))
        port = listener.getsockname()[1]
    engine_args = [fake, "--listen", f"{address}:{port}"]
    key_args = []
    if linux:
        key_env = "EZBX_RUNTIME_TEST_KEY"
        env[key_env] = uuid4().hex
        engine_args += ["--key-env", key_env, "--key-on-models"]
        key_args += ["--key-env", key_env]
    engine = subprocess.Popen(engine_args, env=env)
    name = f"vt-{uuid4().hex[:8]}"
    other = f"{name}-other"
    stream = None
    activity = None
    built = set()
    needs_cleanup = False
    other_created = False
    board = None

    def cli(*args, expected=0, capture=True):
        return run([ezbx, *args], env, expected, capture)

    def result(command, *args, expected=0):
        return json.loads(cli(command, "--box", name, "--json", *args, expected=expected))

    try:
        for _ in range(50):
            check(engine.poll() is None, "fake engine exited")
            try:
                with socket.create_connection((address, port), timeout=0.1):
                    break
            except OSError:
                time.sleep(0.1)
        else:
            raise RuntimeError("fake engine didn't listen")
        if harness == "pi":
            board = BoardFixture(address, env)
        since = datetime.now(timezone.utc).isoformat()
        create = ["--tools", "none", "--harness", harness, "--network", "off", "--memory", "2g"]
        reference = folder / "reference"
        reference.mkdir()
        (reference / "visible.txt").write_text("reference\n", encoding="utf-8")
        (reference / ".env").write_text("example placeholder\n", encoding="utf-8")
        workspace = test_workspace(folder / "work")
        first_board, second_board = board.flags if board is not None else ([], [])
        check(result("create", "--workspace", workspace, "--url", f"http://{address}:{port}",
                     "--api", "openai", "--readonly", reference, *key_args, *create, *first_board)["ok"], "create failed")
        cli("create", "--box", other, "--workspace", test_workspace(folder / "other"), *create, *second_board)
        other_created = True
        config = folder / "home" / "ezbx.toml"
        config.write_text(config.read_text(encoding="utf-8").replace(
            "[engine]\n", '[engine]\ndefault_model = "fake-model"\n', 1
        ), encoding="utf-8")
        cli("events", "--jsonl", expected=2)
        stream = EventStream([ezbx, "events", "--jsonl", "--box", name, "--since", since], env)
        created = stream.expect("box.created", name)
        activity = EventStream([ezbx, "events", "--jsonl", "--gateway", "--box", name, "--since", since], env)

        before = image_tags()
        print(f"Building the pinned {harness} and gateway images", flush=True)
        try:
            cli("harness", "update", "--box", name, capture=False)
        finally:
            image_record = folder / "home" / "images.json"
            if image_record.exists():
                images = json.loads(image_record.read_text(encoding="utf-8"))["images"]
                built = {image["tag"] for image in images.values()} - before
        needs_cleanup = True
        try:
            started = result("start")
            check(started["ok"] and started["data"]["state"] == "running", "box didn't start")
        except (RuntimeError, AssertionError):
            gateway = f"ezbx-{name}-gateway"
            if linux:
                print(f"Host account: uid={os.getuid()} gid={os.getgid()}", flush=True)
                state = folder / "home" / "state" / name
                for filename in ("admin-token", "engine-key", "approved-hosts", "logs"):
                    try:
                        details = (state / filename).stat()
                    except FileNotFoundError:
                        continue
                    print(f"{filename}: uid={details.st_uid} gid={details.st_gid} mode={details.st_mode & 0o777:o}",
                          flush=True)
            for args in (
                ["inspect", "--format", "Gateway: user={{.Config.User}} state={{.State.Status}} exit={{.State.ExitCode}}", gateway],
                ["logs", "--tail", "30", gateway],
            ):
                try:
                    subprocess.run(["docker", *args], check=False, timeout=10)
                except (OSError, subprocess.TimeoutExpired) as error:
                    print(f"Could not collect gateway diagnostics: {error}", file=sys.stderr)
            raise
        check(result("status")["data"]["state"] == "running", "status didn't report running")
        stream.expect("box.started", name)

        isolation = json.loads(run(["docker", "network", "inspect", f"ezbx-{name}-inside"]))[0]
        check(isolation["Internal"] and not isolation["EnableIPv6"] and
              isolation["Options"]["com.docker.network.bridge.gateway_mode_ipv4"] == "isolated",
              "inside network lost its isolation settings")
        check(set(isolation["Containers"]) and
              {item["Name"] for item in isolation["Containers"].values()} ==
              {f"ezbx-{name}-box", f"ezbx-{name}-gateway"}, "unexpected inside network members")

        cli("doctor", "--box", name, capture=False)
        probe = """
const fs = require('node:fs');
const home = process.env.HOME;
const read = file => JSON.parse(fs.readFileSync(home + file));
let model = 'default';
if (process.argv[1] === 'pi') model = read('/.pi/agent/settings.json').defaultModel;
if (process.argv[1] === 'opencode') model = read('/.config/opencode/opencode.json').model.replace('ezbx/', '');
if (fs.readFileSync('/readonly/reference/visible.txt', 'utf8').trim() !== 'reference' ||
    fs.readFileSync('/readonly/reference/.env', 'utf8') !== '') {
  throw new Error('unexpected read-only mount contents');
}
fs.writeFileSync('/workspace/created.txt', 'workspace is writable');
(async () => {
  const url = 'http://gateway:8000/v1/';
  const modelList = await (await fetch(url + 'models')).json();
  const reply = await fetch(url + 'chat/completions', {
    method: 'POST', headers: {'content-type': 'application/json'},
    body: JSON.stringify({model, messages: [{role: 'user', content: 'Hi'}]})
  });
  console.log(JSON.stringify({model, ids: modelList.data.map(x => x.id),
    requestId: reply.headers.get('x-ezbx-request-id'), status: reply.status,
    reply: (await reply.json()).choices[0].message.content}));
})().catch(e => { console.error(e); process.exitCode = 1; });
"""
        command = result("exec", "--", "node", "-e", probe, harness)
        value = json.loads(command["data"]["stdout"])
        request_id = value.pop("requestId")
        check(value == {"model": "default", "ids": ["fake-model", "default"], "status": 200,
                        "reply": FAKE_REPLY}, f"unexpected model result: {value}")
        first = stream.expect("exec.started", name)["data"]
        last = stream.expect("exec.exited", name)["data"]
        check(first == {"execId": last["execId"], "program": "node", "argCount": 3} and
              last["exitCode"] == 0 and not last["timedOut"], "incorrect exec metadata")
        request = activity.expect("gateway.request", name, lambda data: data["requestId"] == request_id)
        check(request["data"]["endpoint"] == CHAT_COMPLETIONS and request["data"]["status"] == 200 and
              request["data"]["tokensIn"] == 1 and request["data"]["tokensOut"] == 1,
              "incorrect gateway request metadata")

        refused = result("exec", "--", "node", "-e",
                         "require('node:http').get({host:'gateway',port:3128,path:'http://example.com/'},"
                         "r=>{console.log(r.statusCode);r.resume()})")
        check(refused["data"]["stdout"].strip() == "403", "proxy did not refuse the request")
        stream.expect("exec.started", name)
        stream.expect("exec.exited", name)
        blocked = activity.expect("gateway.blocked_host", name, lambda data: data["host"] == "example.com"
                                  and not data.get("doctor"))
        check(blocked["data"]["status"] == 403 and blocked["data"]["reason"] == "network_off",
              "incorrect blocked host metadata")

        command, endpoint = HARNESS_SMOKES[harness]
        reply = result("exec", "--timeout", "90s", "--", *command, "say hi")["data"]
        check(reply["exitCode"] == 0 and FAKE_REPLY in reply["stdout"],
              f"{harness} did not answer through the gateway: {reply}")
        stream.expect("exec.started", name)
        stream.expect("exec.exited", name)
        activity.expect("gateway.request", name, lambda data: data["endpoint"] == endpoint and data["status"] == 200)
        print(f"Passed {harness} completion through the fake engine via {endpoint}", flush=True)

        if harness == "hermes":
            help_text = result("exec", "--", "hermes", "chat", "--help")["data"]
            check(help_text["exitCode"] == 0 and all(flag in help_text["stdout"] for flag in
                  ("stream-json", "--max-turns", "--ignore-rules")), "missing Hermes chat flags")
            stream.expect("exec.started", name)
            stream.expect("exec.exited", name)
            chat = result("exec", "--timeout", "90s", "--", "hermes", "chat", "--format",
                          "stream-json", "--max-turns", "1", "--ignore-rules", "-q", "say hi")["data"]
            check(chat["exitCode"] == 0, f"structured chat failed: {chat}")
            records = [json.loads(line) for line in chat["stdout"].splitlines()]
            # v1.0.8 assigns the session ID after emitting init.
            chunks = records[1:-1]
            check(len(chunks) > 1 and records[0]["type"] == "system" and records[0]["subtype"] == "init"
                  and all(r["type"] == "text" and r["text"] for r in chunks)
                  and "".join(r["text"] for r in chunks) == FAKE_REPLY
                  and records[-1]["type"] == "result" and records[-1]["exit_code"] == 0
                  and records[-1]["session_id"] and records[-1]["text"] == FAKE_REPLY, f"bad stream: {records}")
            stream.expect("exec.started", name)
            stream.expect("exec.exited", name)
            activity.expect("gateway.request", name, lambda data: data["endpoint"] == endpoint and data["status"] == 200)
            print("Passed Hermes chat flags and structured init, text and result", flush=True)

        if harness == "pi":
            request = exercise_gateway_consumer(ezbx, env, name, result, stream, activity, request, blocked)
            print("Passed gateway consumer reconnect, deduplication, and retention recovery", flush=True)
        timed = result("exec", "--timeout", "200ms", "--", "sleep", "3", expected=1)
        check(timed["error"]["code"] == "timeout", "exec did not time out")
        first = stream.expect("exec.started", name)["data"]
        last = stream.expect("exec.exited", name)["data"]
        check(first["execId"] == last["execId"] and last["timedOut"], "timeout was not correlated")

        cli("net", "--box", name, "airgap")
        check(stream.expect("net.changed", name)["data"] ==
              {"previousMode": "off", "networkMode": "airgap"}, "incorrect airgap event")
        denied = result("exec", "--", "node", "-e",
                        "fetch('http://gateway:8000/v1/models').then(r => console.log(r.status))")
        check(denied["data"]["stdout"].strip() == "403", "airgap did not close the model route")
        stream.expect("exec.started", name)
        stream.expect("exec.exited", name)
        cli("net", "--box", name, "off")
        stream.expect("net.changed", name)
        cli("snapshot", "--box", name, "-m", "a note excluded from events")
        snap = stream.expect("snapshot.created", name)["data"]
        check(set(snap) == {"snapshotId", "kind"} and snap["kind"] == "manual", "incorrect snapshot metadata")
        if harness == "pi":
            exercise_airgap_start(cli, folder, f"{name}-offline", address)
        if board is not None:
            check(started["data"]["boardRoute"]["state"] == "active", "start did not report the board listener")
            exercise_board(cli, board, name, other, started["data"]["imageTag"], stream, activity)
        check(result("stop")["data"]["state"] == "stopped", "box didn't stop")
        if board is not None:
            check(not (folder / "home" / "state" / name / "board-key").exists(), "stop left the staged board key")
        stream.expect("box.stopped", name)

        replay = EventStream([ezbx, "events", "--jsonl", "--box", name, "--since", created["ts"]], env)
        try:
            check(replay.expect("box.created", name)["id"] == created["id"], "replay changed event ID")
        finally:
            replay.close()

        gateway_replay = EventStream(
            [ezbx, "events", "--jsonl", "--gateway", "--box", name, "--since", request["ts"]], env
        )
        try:
            check(gateway_replay.expect("gateway.request", name)["id"] == request["id"],
                  "gateway replay changed event ID")
        finally:
            gateway_replay.close()

        check(result("destroy", "--yes", "--remove-config")["ok"], "destroy failed")
        needs_cleanup = False
        destroyed = stream.expect("box.destroyed", name)
        replay = cli("events", "--jsonl", "--box", name, "--since", since, expected=1)
        check([json.loads(line) for line in replay.splitlines()] == [destroyed], "destroy left prior history in replay")
        check(not (folder / "home" / "state" / name / "logs" / "gateway-events.json").exists(),
              "destroy left gateway history on disk")
        other_state = json.loads(cli("status", "--box", other, "--json"))["data"]["state"]
        check(other_state == "stopped", f"second box changed: {other_state}")
        cli("destroy", "--box", other, "--yes", "--remove-config")
        other_created = False
        print(f"Passed {harness} runtime lifecycle, gateway events, replay, alias routing, and isolation", flush=True)
        if harness == "pi":
            print("Passed engine-free airgap startup with gateway logging disabled", flush=True)
            print("Passed doctor recovery of a stopped airgap box", flush=True)
    finally:
        try:
            if activity is not None:
                activity.close()
            if stream is not None:
                stream.close()
            if needs_cleanup:
                result("stop")
                result("destroy", "--yes", "--remove-config")
            if other_created:
                other_state = json.loads(cli("status", "--box", other, "--json"))["data"]["state"]
                if other_state == "running":
                    cli("stop", "--box", other)
                if other_state != "missing":
                    cli("destroy", "--box", other, "--yes", "--remove-config")
            for tag in sorted(built & image_tags()):
                run(["docker", "image", "rm", tag])
        finally:
            if board is not None:
                board.close()
            engine.terminate()
            engine.wait(timeout=10)


if __name__ == "__main__":
    if sys.platform not in ("win32", "linux"):
        raise SystemExit("Use Docker Desktop on Windows or native Docker Engine on Linux.")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--harness", choices=HARNESS_SMOKES, default="pi")
    parser.add_argument("--ezbx", type=Path, help="test an existing ezbx executable instead of building one")
    args = parser.parse_args()
    if args.ezbx is not None and not args.ezbx.is_file():
        parser.error("--ezbx must point to an existing executable")
    with tempfile.TemporaryDirectory(prefix="ezbx-runtime-") as scratch:
        exercise(Path(scratch), args.harness, args.ezbx.resolve() if args.ezbx else None)
