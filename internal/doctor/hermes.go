// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package doctor

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// HermesProbe is the non-secret snapshot collected inside a running box for
// Hermes Discord health checks. Secret values are never collected.
type HermesProbe struct {
	DiscordToken   string `json:"discordToken"`   // set, empty, or missing
	AllowedUsers   string `json:"allowedUsers"`   // set, empty, or missing
	DiscordImport  bool   `json:"discordImport"`  // python import discord succeeded
	SQLiteVersion  string `json:"sqliteVersion"`  // e.g. "3.40.1"
	PID            int    `json:"pid"`            // PID recorded in gateway.pid (0 if absent)
	PIDAlive       bool   `json:"pidAlive"`       // true if PID is currently running
	HasLock        bool   `json:"hasLock"`        // gateway.lock exists
	ProcessRunning bool   `json:"processRunning"` // a hermes gateway process is running
	State          string `json:"state"`          // stopped, starting, connected, fatal, or stale
	Detail         string `json:"detail,omitempty"`
}

// HermesProbeScript inspects Hermes Discord prerequisites inside the box
// without ever printing any secret value.
const HermesProbeScript = `python3 - <<'PY'
import json, os, pathlib, re, sqlite3, subprocess

home = pathlib.Path.home() / ".hermes"
env_path = home / ".env"

def key_state(name):
    if not env_path.is_file():
        return "missing"
    for line in env_path.read_text(errors="ignore").splitlines():
        s = line.strip()
        if not s or s.startswith("#"):
            continue
        if s.startswith("export "):
            s = s[7:].strip()
        if s.startswith(name + "="):
            val = s.split("=", 1)[1].strip().strip('"').strip("'")
            return "set" if val else "empty"
    return "empty"

discord_ok = False
hermes_py = "/opt/ezbx/harnesses/hermes/python/bin/python3"
env = dict(os.environ)
env["PYTHONPATH"] = "/opt/ezbx/harnesses/hermes/packages"
try:
    rc = subprocess.run([hermes_py if os.path.exists(hermes_py) else "python3", "-c", "import discord"],
                        env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=10).returncode
    discord_ok = (rc == 0)
except Exception:
    discord_ok = False

pid = 0
pid_alive = False
pid_file = home / "gateway.pid"
if pid_file.is_file():
    try:
        pid = int(pid_file.read_text().strip())
        os.kill(pid, 0)
        pid_alive = True
    except Exception:
        pid_alive = False

has_lock = (home / "gateway.lock").exists()

proc_running = False
try:
    for p in os.listdir("/proc"):
        if not p.isdigit():
            continue
        try:
            cmd = pathlib.Path("/proc", p, "cmdline").read_bytes().decode("utf-8", "ignore")
        except Exception:
            continue
        if "hermes" in cmd and "gateway" in cmd and "run" in cmd:
            proc_running = True
            break
except Exception:
    pass

state = "stopped"
detail = ""
log_file = home / "gateway.log"
if not log_file.is_file():
    alt = home / "logs" / "gateway.log"
    if alt.is_file():
        log_file = alt

tail = ""
if log_file.is_file():
    try:
        data = log_file.read_bytes()[-16384:]
        tail = data.decode("utf-8", "ignore")
    except Exception:
        tail = ""

if proc_running:
    low = tail.lower()
    if "connected" in low or "ready" in low or "logged in as" in low:
        state = "connected"
    elif "adapter_unavailable" in low or "traceback" in low or "fatal" in low:
        state = "fatal"
    else:
        state = "starting"
elif (pid > 0 and not pid_alive) or has_lock:
    state = "stale"
    detail = "stale gateway.pid or gateway.lock found with no running process"

print(json.dumps({
    "discordToken": key_state("DISCORD_BOT_TOKEN"),
    "allowedUsers": key_state("DISCORD_ALLOWED_USERS"),
    "discordImport": discord_ok,
    "sqliteVersion": sqlite3.sqlite_version,
    "pid": pid,
    "pidAlive": pid_alive,
    "hasLock": has_lock,
    "processRunning": proc_running,
    "state": state,
    "detail": detail,
}))
PY`

var tokenRedactRE = regexp.MustCompile(`(?i)(DISCORD_BOT_TOKEN|GH_TOKEN|GITHUB_TOKEN|BOARD_WORKER_TOKEN|API_KEY|TOKEN|SECRET|PASSWORD)([=:]\s*["']?)[^\s"']+`)
var discordTokenShapeRE = regexp.MustCompile(`\b[A-Za-z0-9_-]{24}\.[A-Za-z0-9_-]{6}\.[A-Za-z0-9_-]{27,}\b`)

// RedactLog strips obvious secret values and Discord bot token shapes from
// log output before returning it to a CLI or GUI viewer.
func RedactLog(s string) string {
	s = tokenRedactRE.ReplaceAllString(s, "${1}${2}[REDACTED]")
	s = discordTokenShapeRE.ReplaceAllString(s, "[REDACTED_TOKEN]")
	return s
}

func hermesChecks(ctx context.Context, r *Report, cfg HostConfig, boxName string) {
	const group = "Hermes & Discord"
	out, err := cfg.Docker(ctx, "exec", boxName, "sh", "-c", HermesProbeScript)
	if err != nil {
		r.add(group, "Hermes probe", Warn, "could not inspect Hermes inside the box", "Ensure the box is running and has python3 available.")
		return
	}
	var p HermesProbe
	if err := json.Unmarshal(out, &p); err != nil {
		r.add(group, "Hermes probe", Warn, "unexpected probe response from box", "")
		return
	}
	applyHermesProbe(r, p)
}

func applyHermesProbe(r *Report, p HermesProbe) {
	const group = "Hermes & Discord"
	if p.DiscordToken == "set" {
		r.add(group, "DISCORD_BOT_TOKEN", Pass, "set in ~/.hermes/.env (value hidden)", "")
	} else {
		r.add(group, "DISCORD_BOT_TOKEN", Warn, p.DiscordToken+" in ~/.hermes/.env", "Set DISCORD_BOT_TOKEN in ~/.hermes/.env inside the box to enable Discord.")
	}
	if p.AllowedUsers == "set" {
		r.add(group, "DISCORD_ALLOWED_USERS", Pass, "set in ~/.hermes/.env (value hidden)", "")
	} else {
		r.add(group, "DISCORD_ALLOWED_USERS", Warn, p.AllowedUsers+" in ~/.hermes/.env", "Set DISCORD_ALLOWED_USERS in ~/.hermes/.env to restrict who can message the bot.")
	}
	if p.DiscordImport {
		r.add(group, "discord.py dependency", Pass, "import discord succeeded", "")
	} else if p.DiscordToken == "set" {
		r.add(group, "discord.py dependency", Fail, "discord.py is not importable in the Hermes Python runtime",
			"Install the pinned Hermes Discord extra (or inside the box as agent: python3 -m pip install --user discord.py).")
	} else {
		r.add(group, "discord.py dependency", Warn, "discord.py is not installed (optional; Discord bot token is not set)",
			"Enable the hermes:discord extra when you want to run the Hermes Discord bot.")
	}
	if p.SQLiteVersion != "" {
		if sqliteOlderThan343(p.SQLiteVersion) {
			r.add(group, "SQLite WAL support", Warn, "SQLite "+p.SQLiteVersion+" triggers Hermes WAL-reset warnings (falls back to journal_mode=DELETE)",
				"Informational only; upgrading the Hermes Python base image beyond Debian 12 will provide a newer SQLite.")
		} else {
			r.add(group, "SQLite WAL support", Pass, "SQLite "+p.SQLiteVersion, "")
		}
	}
	switch p.State {
	case "connected":
		r.add(group, "Hermes gateway", Pass, "running (connected)", "")
	case "starting":
		r.add(group, "Hermes gateway", Pass, "running (starting)", "")
	case "stale":
		r.add(group, "Hermes gateway", Warn, "stale gateway.pid or gateway.lock with no running process",
			"Run: ezbx hermes restart --clear-stale")
	case "fatal":
		r.add(group, "Hermes gateway", Fail, "running process logged a fatal/adapter error",
			"Check logs with: ezbx hermes logs --lines 50")
	default:
		r.add(group, "Hermes gateway", Skip, "stopped (start with: ezbx hermes start)", "")
	}
}

func sqliteOlderThan343(ver string) bool {
	parts := strings.Split(ver, ".")
	if len(parts) < 2 {
		return false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return maj < 3 || (maj == 3 && min < 43)
}
