// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"context"
	"os/exec"
	"sync"
	"time"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// App exposes ezbx runtime-contract operations to the Wails frontend.
// Secret values are never stored or returned across the JS boundary.
type App struct {
	ctx        context.Context
	ezbxBin    string
	bridges    *bridgeManager
	mu         sync.Mutex
	stopEvents context.CancelFunc
	trayStop   func()
}

func NewApp() *App {
	return &App{
		ezbxBin: findEzbxBinary(),
		bridges: newBridgeManager(sidecarConfigFile()),
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.startTray()
}

func (a *App) shutdown(ctx context.Context) {
	a.StopEventStream()
	a.stopTray()
	a.bridges.StopAll()
}

func (a *App) EzbxPath() string { return a.ezbxBin }

func (a *App) Version() CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 10*time.Second, "version", "--json")
}

func (a *App) ConfigShow() CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 15*time.Second, "config", "show", "--json")
}

func (a *App) BoxStatus(boxName string) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 20*time.Second, boxArgs("status", boxName, "--json")...)
}

func (a *App) StartBox(boxName string) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 10*time.Minute, boxArgs("start", boxName, "--json")...)
}

func (a *App) StopBox(boxName string) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 2*time.Minute, boxArgs("stop", boxName, "--json")...)
}

func (a *App) DestroyBox(boxName string, removeConfig bool) CLIResult {
	extra := []string{"--yes", "--json"}
	if removeConfig {
		extra = append(extra, "--remove-config")
	}
	return runCLI(a.ctx, a.ezbxBin, 5*time.Minute, boxArgs("destroy", boxName, extra...)...)
}

func (a *App) CreateBox(req CreateBoxRequest) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 30*time.Second, buildCreateArgs(req)...)
}

func (a *App) UpdateBox(req UpdateBoxRequest) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 30*time.Second, buildBoxUpdateArgs(req)...)
}

func (a *App) SetEngine(req SetEngineRequest) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 30*time.Second, buildEngineSetArgs(req)...)
}

func (a *App) DetectEngines() CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 15*time.Second, "engine", "detect", "--json")
}

func (a *App) ListProfiles() CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 10*time.Second, "init", "--list-profiles", "--json")
}

func (a *App) ListTools() CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 10*time.Second, "tools", "list", "--json")
}

func (a *App) NetStatus(boxName string) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 20*time.Second, boxArgs("net", boxName, "--json")...)
}

func (a *App) SetNetMode(boxName, mode string) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 20*time.Second, "net", "--box", boxName, mode)
}

func (a *App) AllowHost(boxName, host string) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 20*time.Second, "net", "--box", boxName, "allow", host)
}

func (a *App) RemoveHost(boxName, host string) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 20*time.Second, "net", "--box", boxName, "remove", host)
}

func (a *App) RunDoctor(boxName string) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 3*time.Minute, boxArgs("doctor", boxName, "--json")...)
}

func (a *App) HermesStatus(boxName string) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 25*time.Second, boxArgs("hermes", boxName, "status", "--json")...)
}

func (a *App) HermesStart(boxName string, clearStale bool) CLIResult {
	extra := []string{"--json"}
	if clearStale {
		extra = append(extra, "--clear-stale")
	}
	return runCLI(a.ctx, a.ezbxBin, 30*time.Second, append([]string{"hermes", "start", "--box", boxName}, extra...)...)
}

func (a *App) HermesStop(boxName string) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 30*time.Second, "hermes", "stop", "--box", boxName, "--json")
}

func (a *App) HermesRestart(boxName string, clearStale bool) CLIResult {
	extra := []string{"--json"}
	if clearStale {
		extra = append(extra, "--clear-stale")
	}
	return runCLI(a.ctx, a.ezbxBin, 30*time.Second, append([]string{"hermes", "restart", "--box", boxName}, extra...)...)
}

func (a *App) HermesLogs(boxName string, lines int) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 20*time.Second, "hermes", "logs", "--box", boxName, "--lines", linesArg(lines), "--json")
}

func (a *App) ListSnapshots(boxName string) CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 30*time.Second, boxArgs("snapshot", boxName, "list", "--json")...)
}

func (a *App) TakeSnapshot(boxName, note string) CLIResult {
	args := []string{"snapshot", "--box", boxName, "--json"}
	if note != "" {
		args = append(args, "-m", note)
	}
	return runCLI(a.ctx, a.ezbxBin, 2*time.Minute, args...)
}

func (a *App) ReviewSnapshot(boxName, id string, diff bool) CLIResult {
	args := []string{"review", "--box", boxName, "--json"}
	if diff {
		args = append(args, "--diff")
	}
	if id != "" {
		args = append(args, id)
	}
	return runCLI(a.ctx, a.ezbxBin, 2*time.Minute, args...)
}

func (a *App) RewindSnapshot(boxName, id string) CLIResult {
	args := []string{"rewind", "--box", boxName, "--yes", "--json"}
	if id != "" {
		args = append(args, id)
	}
	return runCLI(a.ctx, a.ezbxBin, 2*time.Minute, args...)
}

func (a *App) HarnessUpdates() CLIResult {
	return runCLI(a.ctx, a.ezbxBin, 20*time.Second, "harness", "updates", "--json")
}

func (a *App) PickFolder(title string) (string, error) {
	return wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{Title: title})
}

func (a *App) PickFile(title string) (string, error) {
	return wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{Title: title})
}

func (a *App) StartEventStream(boxName string) {
	a.StopEventStream()
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	a.stopEvents = cancel
	a.mu.Unlock()
	go func() {
		_ = streamEventLines(ctx, a.ezbxBin, boxName, func(line string) {
			wailsRuntime.EventsEmit(a.ctx, "ezbx:event", line)
		})
	}()
}

func (a *App) StopEventStream() {
	a.mu.Lock()
	cancel := a.stopEvents
	a.stopEvents = nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// BuildBox streams `ezbx build` output to the frontend as "ezbx:build" events.
func (a *App) BuildBox(boxName string) CLIResult {
	args := []string{"build"}
	if boxName != "" {
		args = append(args, "--box", boxName)
	}
	ctx, cancel := context.WithTimeout(a.ctx, 45*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.ezbxBin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 4096), 256<<10)
	for sc.Scan() {
		wailsRuntime.EventsEmit(a.ctx, "ezbx:build", sc.Text())
	}
	if err := cmd.Wait(); err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	return CLIResult{OK: true, Output: "Build complete."}
}

func (a *App) BridgeConfigGet(boxName string) BridgeConfig {
	cfg, _ := a.bridges.GetConfig(boxName)
	return cfg
}

func (a *App) BridgeConfigSet(boxName string, cfg BridgeConfig) CLIResult {
	if err := a.bridges.SetConfig(boxName, cfg); err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	return CLIResult{OK: true, Output: "Saved host bridge command."}
}

func (a *App) BridgeStatus(boxName, fallbackURL string) BridgeStatus {
	return a.bridges.Status(boxName, fallbackURL)
}

func (a *App) BridgeStart(boxName string) CLIResult {
	if err := a.bridges.Start(boxName); err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	return CLIResult{OK: true, Output: "Started host bridge."}
}

func (a *App) BridgeStop(boxName string) CLIResult {
	a.bridges.Stop(boxName)
	return CLIResult{OK: true, Output: "Stopped host bridge."}
}

func (a *App) BridgeRestart(boxName string) CLIResult {
	a.bridges.Stop(boxName)
	if err := a.bridges.Start(boxName); err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	return CLIResult{OK: true, Output: "Restarted host bridge."}
}

func (a *App) FixGitCRLF(repoDir string) CLIResult {
	return fixGitCRLF(repoDir)
}

func (a *App) BoardKeyCredStatus(boxName string) CLIResult {
	return boardKeyCredStatus(boxName)
}

func (a *App) BoardKeyCredSave(boxName, secret string) CLIResult {
	return boardKeyCredSave(boxName, secret)
}

func (a *App) BoardKeyCredDelete(boxName string) CLIResult {
	return boardKeyCredDelete(boxName)
}

func (a *App) BoardKeyCredSyncFile(boxName, destPath string) CLIResult {
	return boardKeyCredSyncFile(boxName, destPath)
}
