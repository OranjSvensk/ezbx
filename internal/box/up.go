// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package box

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// Docker runs one docker command, with stdin when it isn't nil, and returns
// what it printed. What docker prints on standard error comes back in the
// error. It is a field so tests can replace it.
type Docker func(ctx context.Context, stdin []byte, args ...string) ([]byte, error)

// Runner carries out a plan.
type Runner struct {
	Docker Docker
	Out    io.Writer     // progress, one line per step
	Wait   time.Duration // how long to wait for the gateway; 0 means 45s
	Sleep  func(time.Duration)
	Getenv func(string) string // reads the engine key's variable; nil means os.Getenv
}

func (r *Runner) say(format string, a ...any) {
	if r.Out != nil {
		fmt.Fprintf(r.Out, format+"\n", a...)
	}
}

func (r *Runner) run(ctx context.Context, args ...string) ([]byte, error) {
	return r.Docker(ctx, nil, args...)
}

// foundOwned describes a Docker resource looked up by exact name with its
// ezbx.managed and ezbx.box labels.
type foundOwned struct {
	Exists, Managed bool
	BoxLabel        string
}

// LookupOwned finds a container, network or volume by exact name and returns
// its ezbx.managed and ezbx.box label metadata.
func (r *Runner) LookupOwned(ctx context.Context, kind, name string) (foundOwned, error) {
	var args []string
	switch kind {
	case "container":
		args = []string{"container", "ls", "-a", "--filter", "name=" + name, "--format", `{{.Names}}|{{.Label "ezbx.managed"}}|{{.Label "ezbx.box"}}`}
	case "network", "volume":
		args = []string{kind, "ls", "--filter", "name=" + name, "--format", `{{.Name}}|{{.Label "ezbx.managed"}}|{{.Label "ezbx.box"}}`}
	default:
		return foundOwned{}, errors.New("unknown kind " + kind)
	}
	out, err := r.run(ctx, args...)
	if err != nil {
		return foundOwned{}, fmt.Errorf("docker %s ls: %w", kind, err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), "|", 3)
		if len(parts) >= 2 && parts[0] == name {
			boxLabel := ""
			if len(parts) == 3 {
				boxLabel = parts[2]
			}
			return foundOwned{Exists: true, Managed: parts[1] == "true", BoxLabel: boxLabel}, nil
		}
	}
	return foundOwned{}, nil
}

// ManagedResource describes one Docker container, network or volume carrying
// ezbx.managed=true.
type ManagedResource struct {
	Kind     string
	Name     string
	BoxLabel string
	Image    string
	Running  bool
	Health   string
	Role     string
}

// ListManagedResources lists containers, networks and volumes labeled
// ezbx.managed=true so box listing and inspection reflect real Docker ownership.
func (r *Runner) ListManagedResources(ctx context.Context) ([]ManagedResource, error) {
	var outList []ManagedResource
	if out, err := r.run(ctx, "container", "ls", "-a", "--filter", "label="+ManagedLabel, "--format", `{{.Names}}|{{.Label "ezbx.box"}}|{{.Image}}|{{.State}}|{{.Label "ezbx.role"}}`); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			f := strings.SplitN(strings.TrimSpace(line), "|", 5)
			if len(f) == 5 && f[0] != "" {
				outList = append(outList, ManagedResource{
					Kind: "container", Name: f[0], BoxLabel: f[1], Image: f[2],
					Running: f[3] == "running", Role: f[4],
				})
			}
		}
	} else {
		return nil, fmt.Errorf("listing managed containers: %w", err)
	}
	for _, kind := range []string{"network", "volume"} {
		out, err := r.run(ctx, kind, "ls", "--filter", "label="+ManagedLabel, "--format", `{{.Name}}|{{.Label "ezbx.box"}}`)
		if err != nil {
			return nil, fmt.Errorf("listing managed %ss: %w", kind, err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			f := strings.SplitN(strings.TrimSpace(line), "|", 2)
			if len(f) == 2 && f[0] != "" {
				outList = append(outList, ManagedResource{Kind: kind, Name: f[0], BoxLabel: f[1]})
			}
		}
	}
	return outList, nil
}

// found describes a Docker resource looked up by its exact name.
type found struct {
	exists, managed bool
}

// lookup finds a container, network or volume by exact name and reports
// whether ezbx made it. Docker's name filter matches parts of names, so the
// exact name is checked here.
func (r *Runner) lookup(ctx context.Context, kind, name string) (found, error) {
	var args []string
	switch kind {
	case "container":
		args = []string{"container", "ls", "-a", "--filter", "name=" + name, "--format", `{{.Names}}|{{.Label "ezbx.managed"}}`}
	case "network", "volume":
		args = []string{kind, "ls", "--filter", "name=" + name, "--format", `{{.Name}}|{{.Label "ezbx.managed"}}`}
	default:
		return found{}, errors.New("unknown kind " + kind)
	}
	out, err := r.run(ctx, args...)
	if err != nil {
		return found{}, fmt.Errorf("docker %s ls: %w", kind, err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		n, label, _ := strings.Cut(strings.TrimSpace(line), "|")
		if n == name {
			return found{exists: true, managed: label == "true"}, nil
		}
	}
	return found{}, nil
}

// CheckDocker makes sure the Docker engine answers and is new enough for the
// isolated network option.
func (r *Runner) CheckDocker(ctx context.Context) error {
	out, err := r.run(ctx, "version", "--format", "{{.Server.Version}}")
	if err != nil {
		return coded(CodeDockerUnavailable, "the Docker engine doesn't answer (%v). Start Docker and check your active context, then try again", firstLine(err))
	}
	v := strings.TrimSpace(string(out))
	major, _ := strconv.Atoi(strings.SplitN(v, ".", 2)[0])
	if major < 28 {
		return coded(CodeDockerUnavailable, "Docker Engine %s is too old: ezbx needs 28 or later for the isolated network option. Update Docker", v)
	}
	return nil
}

// Up creates and starts everything in the plan. It refuses to touch any
// resource with one of the box's names that ezbx didn't create. If the box
// is already up, it says so and changes nothing.
func (r *Runner) Up(ctx context.Context, p Plan) (upErr error) {
	if err := r.CheckDocker(ctx); err != nil {
		return err
	}
	// A key that can't work stops up before anything is made.
	key := ""
	if p.KeyEnv != "" {
		getenv := r.Getenv
		if getenv == nil {
			getenv = os.Getenv
		}
		var err error
		if key, err = KeyFromEnv(p.KeyEnv, getenv); err != nil {
			return err
		}
	}
	boardKey, err := r.boardKey(p)
	if err != nil {
		return err
	}
	// Each image must be the one ezbx build made from these inputs.
	for _, img := range []Image{p.GatewayImage, p.BoxImage} {
		out, err := r.run(ctx, "image", "inspect", "--format", `{{index .Config.Labels "ezbx.inputs"}}`, img.Tag)
		if err != nil {
			return coded(CodeImageMismatch, "the image %s isn't built yet. Run ezbx build (it needs the internet once), then ezbx up", img.Tag)
		}
		if got := strings.TrimSpace(string(out)); got != img.Inputs {
			return coded(CodeImageMismatch, "the image %s wasn't built by ezbx build from these files. Remove it, then run ezbx build", img.Tag)
		}
	}

	// Containers: none may exist yet.
	for _, name := range []string{p.Names.Gateway, p.Names.Box} {
		f, err := r.lookup(ctx, "container", name)
		if err != nil {
			return err
		}
		if f.exists && !f.managed {
			return fmt.Errorf("a container named %s exists, but ezbx didn't create it, so ezbx won't touch it. Rename or remove it yourself", name)
		}
		if f.exists {
			return coded(CodeAlreadyRunning, "box %q is already up (or partly up). To apply changes, run ezbx down, then ezbx up", p.Box)
		}
	}

	// Networks and the home volume may be left from an earlier run. They are
	// reused only if ezbx made them, and the inside network only if it is
	// still isolated.
	if err := r.ensureNetwork(ctx, p.Names.Inside, p.InsideNetworkArgs(), true); err != nil {
		return err
	}
	if p.Board != nil {
		p.BoardSubnet, err = r.boardSubnet(ctx, p.Names.Inside)
		if err != nil {
			return err
		}
	}
	if err := r.ensureNetwork(ctx, p.Names.Outside, p.OutsideNetworkArgs(), false); err != nil {
		return err
	}
	if f, err := r.lookup(ctx, "volume", p.Names.Home); err != nil {
		return err
	} else if f.exists && !f.managed {
		return fmt.Errorf("a volume named %s exists, but ezbx didn't create it, so ezbx won't use it", p.Names.Home)
	} else if !f.exists {
		if _, err := r.run(ctx, p.HomeVolumeArgs()...); err != nil {
			return fmt.Errorf("creating the home volume: %w", err)
		}
		r.say("created volume %s (the agent's home)", p.Names.Home)
	} else {
		r.say("kept volume %s (the agent's home)", p.Names.Home)
	}

	// Host folders.
	if err := os.MkdirAll(p.Workspace, 0o700); err != nil {
		return fmt.Errorf("creating the workspace: %w", err)
	}
	if err := os.MkdirAll(p.StateDir, 0o700); err != nil {
		return fmt.Errorf("creating the state folder: %w", err)
	}
	if p.LogOn {
		if err := os.MkdirAll(p.LogDir(), 0o700); err != nil {
			return fmt.Errorf("creating the log folder: %w", err)
		}
	}
	made, err := EnsureToken(p.TokenFile())
	if err != nil {
		return err
	}
	if made {
		r.say("created the admin token in %s", p.StateDir)
	}
	// The engine's key goes to a file only the gateway mounts. Without a key,
	// any file an earlier engine left is removed.
	var createdGateway string
	var stagedEngineKey, stagedBoardKey bool
	defer func() {
		if upErr == nil || (!stagedEngineKey && !stagedBoardKey) {
			return
		}
		if createdGateway != "" {
			cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if _, err := r.run(cleanup, "container", "rm", "--force", createdGateway); err != nil {
				upErr = errors.Join(upErr, fmt.Errorf("could not remove the incomplete gateway: %w", err))
				return
			}
		}
		if stagedEngineKey {
			_, err := RemoveKeyFile(p.StateDir)
			upErr = errors.Join(upErr, err)
		}
		if stagedBoardKey {
			upErr = errors.Join(upErr, removeBoardKey(p.StateDir))
		}
	}()
	if p.KeyEnv != "" {
		if err := WriteKeyFile(p.KeyFile(), key); err != nil {
			return err
		}
		stagedEngineKey = true
	} else if _, err := RemoveKeyFile(p.StateDir); err != nil {
		return err
	}
	if err := EnsureHosts(p.ApprovedFile()); err != nil {
		return fmt.Errorf("creating the approved-hosts file: %w", err)
	}
	// The gateway refuses a broken file, so say why here instead.
	if _, err := ReadHosts(p.ApprovedFile()); err != nil {
		return fmt.Errorf("%w. Fix or remove that line, then run ezbx up again", err)
	}

	// What the read-only folders mask, for ezbx shell to check again.
	if len(p.ReadOnly) > 0 {
		if err := WriteMasks(p.StateDir, p.ReadOnly); err != nil {
			return err
		}
	} else if err := RemoveMasks(p.StateDir); err != nil {
		return err
	}

	// The gateway, then the box.
	if p.Board != nil {
		if err := writeKeyFile(p.BoardKeyFile(), boardKey, protectBoardKey, publishBoardKey); err != nil {
			return fmt.Errorf("staging the board key: %w", err)
		}
		stagedBoardKey = true
	}
	out, err := r.run(ctx, p.GatewayArgs()...)
	if err != nil {
		return fmt.Errorf("creating the gateway: %w%s", err, cleanupHint)
	}
	createdGateway = strings.TrimSpace(string(out))
	if createdGateway == "" {
		createdGateway = p.Names.Gateway
	}
	if _, err := r.run(ctx, p.ConnectInsideArgs()...); err != nil {
		return fmt.Errorf("connecting the gateway to the inside network: %w%s", err, cleanupHint)
	}
	if _, err := r.run(ctx, "start", p.Names.Gateway); err != nil {
		return fmt.Errorf("starting the gateway: %w%s", err, cleanupHint)
	}
	if p.Upstream == "" {
		r.say("started %s (network %s)", p.Names.Gateway, p.Network)
	} else {
		r.say("started %s (engine %s at %s, network %s)", p.Names.Gateway, p.EngineName, p.Upstream, p.Network)
	}
	if err := r.waitHealthy(ctx, p.Names.Gateway); err != nil {
		return err
	}

	if _, err := r.run(ctx, p.BoxArgs()...); err != nil {
		return fmt.Errorf("creating the box: %w%s", err, cleanupHint)
	}
	if len(p.HomeFiles) > 0 {
		data, err := p.HomeTar()
		if err != nil {
			return err
		}
		if _, err := r.Docker(ctx, data, p.HomeCopyArgs()...); err != nil {
			return fmt.Errorf("copying the harness config into the box: %w%s", err, cleanupHint)
		}
	}
	if _, err := r.run(ctx, "start", p.Names.Box); err != nil {
		return fmt.Errorf("starting the box: %w%s", err, cleanupHint)
	}
	r.say("started %s (workspace %s, harnesses %s)", p.Names.Box, p.Workspace, strings.Join(p.Harnesses, ", "))
	// The box works, but the agent can't change anything: say so now
	// rather than when the agent's first write fails.
	if why := r.WorkspaceProblem(ctx, p); why != "" {
		r.say("warning: %s", why)
	}
	return nil
}

const cleanupHint = ". Run ezbx down to remove what was made, then try again"

func (r *Runner) ensureNetwork(ctx context.Context, name string, create []string, inside bool) error {
	f, err := r.lookup(ctx, "network", name)
	if err != nil {
		return err
	}
	if f.exists && !f.managed {
		return fmt.Errorf("a network named %s exists, but ezbx didn't create it, so ezbx won't use it", name)
	}
	if !f.exists {
		if _, err := r.run(ctx, create...); err != nil {
			return fmt.Errorf("creating network %s: %w", name, err)
		}
		r.say("created network %s", name)
		return nil
	}
	out, err := r.run(ctx, "network", "inspect", name)
	if err != nil {
		return fmt.Errorf("inspecting network %s: %w", name, err)
	}
	var list []struct {
		Internal   bool              `json:"Internal"`
		EnableIPv6 bool              `json:"EnableIPv6"`
		Options    map[string]string `json:"Options"`
	}
	if json.Unmarshal(out, &list) != nil || len(list) != 1 {
		return fmt.Errorf("unexpected answer from docker network inspect %s", name)
	}
	n := list[0]
	if inside && (!n.Internal || n.Options[isolatedOption] != "isolated" || n.EnableIPv6 || n.Options[ipv6Option] == "true") {
		return fmt.Errorf("network %s exists but isn't isolated. Run ezbx down, then ezbx up, to recreate it", name)
	}
	if !inside && n.Internal {
		return fmt.Errorf("network %s exists but is internal, so the gateway can't reach the engine. Run ezbx down, then ezbx up", name)
	}
	r.say("kept network %s", name)
	return nil
}

// waitHealthy waits for the gateway's healthcheck to pass, and shows its
// last log lines if it stops or fails.
func (r *Runner) waitHealthy(ctx context.Context, name string) error {
	wait := r.Wait
	if wait == 0 {
		wait = 45 * time.Second
	}
	sleep := r.Sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	deadline := time.Now().Add(wait)
	last := ""
	for {
		out, err := r.run(ctx, "container", "inspect", "--format", `{{.State.Running}}|{{if .State.Health}}{{.State.Health.Status}}{{end}}`, name)
		if err != nil {
			return fmt.Errorf("checking the gateway: %w", err)
		}
		running, health, _ := strings.Cut(strings.TrimSpace(string(out)), "|")
		last = health
		if running != "true" {
			return fmt.Errorf("the gateway stopped right after starting.%s%s", r.logTail(ctx, name), cleanupHint)
		}
		if health == "healthy" {
			r.say("gateway is healthy")
			return nil
		}
		if health == "unhealthy" || time.Now().After(deadline) {
			break
		}
		sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("the gateway isn't healthy (status %q).%s%s", last, r.logTail(ctx, name), cleanupHint)
}

func (r *Runner) logTail(ctx context.Context, name string) string {
	out, err := r.run(ctx, "logs", "--tail", "5", name)
	if err != nil || len(strings.TrimSpace(string(out))) == 0 {
		return " See docker logs " + name + "."
	}
	return " Its last lines:\n" + strings.TrimRight(string(out), "\n") + "\n"
}

// Down removes the box's containers and networks, only those ezbx made,
// then the engine key file in stateDir, which only the gateway used. The
// home volume, the rest of the state folder and the workspace are kept.
func (r *Runner) Down(ctx context.Context, box, stateDir string) error {
	return r.DownReviewed(ctx, box, stateDir, nil)
}

// DownReviewed uses immutable Docker IDs when a cleanup plan was supplied.
func (r *Runner) DownReviewed(ctx context.Context, box, stateDir string, ids map[string]string) error {
	if err := r.CheckDocker(ctx); err != nil {
		return err
	}
	n := NamesFor(box)
	var refused []string
	removed := 0
	for _, item := range []struct{ kind, name string }{
		{"container", n.Box}, {"container", n.Gateway}, {"network", n.Inside}, {"network", n.Outside},
	} {
		f, err := r.LookupOwned(ctx, item.kind, item.name)
		if err != nil {
			return err
		}
		switch {
		case !f.Exists:
			continue
		case !f.Managed || f.BoxLabel != box:
			refused = append(refused, item.kind+" "+item.name)
			continue
		}
		ref := item.name
		if ids != nil {
			ref = ids[item.name]
			if ref == "" {
				return fmt.Errorf("unexpected resource %s; preview again", item.name)
			}
		}
		args := []string{"network", "rm", ref}
		if item.kind == "container" {
			args = []string{"container", "rm", "--force", ref}
		}
		if _, err := r.run(ctx, args...); err != nil {
			return fmt.Errorf("removing %s %s: %w", item.kind, item.name, err)
		}
		removed++
		r.say("removed %s %s", item.kind, item.name)
	}
	// The box is gone, so the record of its masks goes too.
	if err := RemoveMasks(stateDir); err != nil {
		return err
	}
	// The gateway is gone (or was never ezbx's), so its key goes too.
	if had, err := RemoveKeyFile(stateDir); err != nil {
		return err
	} else if had {
		removed++
		r.say("removed the engine key file")
	}
	if err := removeBoardKey(stateDir); err != nil {
		return err
	}
	if removed == 0 && len(refused) == 0 {
		r.say("box %q was not up; nothing to remove", box)
	}
	if len(refused) > 0 {
		return fmt.Errorf("left alone because ownership did not match: %s", strings.Join(refused, ", "))
	}
	return nil
}

// EnsureToken creates the admin token file if it is missing: 32 random bytes
// as 64 hex characters, readable only by this user. An existing token is kept
// if it is long enough. It reports whether it made a new one.
func EnsureToken(file string) (bool, error) {
	if data, err := os.ReadFile(file); err == nil {
		if len(strings.TrimSpace(string(data))) < 32 {
			return false, fmt.Errorf("the admin token in %s is shorter than 32 characters. Delete the file and run ezbx up again to make a new one", file)
		}
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return false, err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false, fmt.Errorf("creating the admin token: %w", err)
	}
	if _, err := f.WriteString(hex.EncodeToString(b)); err != nil {
		f.Close()
		return false, err
	}
	return true, f.Close()
}

func firstLine(err error) string {
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
}
