// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Envelope mirrors ezbx's contractVersion 1 JSON response envelope.
type Envelope struct {
	OK              bool            `json:"ok"`
	Box             string          `json:"box,omitempty"`
	ContractVersion int             `json:"contractVersion"`
	Data            json.RawMessage `json:"data,omitempty"`
	Error           *ContractError  `json:"error,omitempty"`
}

// ContractError is the machine-readable error returned by ezbx --json.
type ContractError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// CLIResult is a safe, structured wrapper returned to the Wails frontend.
type CLIResult struct {
	OK     bool   `json:"ok"`
	Code   string `json:"code,omitempty"`
	Error  string `json:"error,omitempty"`
	Output string `json:"output,omitempty"`
	Data   any    `json:"data,omitempty"`
}

// CreateBoxRequest holds fields for the New Sandbox wizard.
type CreateBoxRequest struct {
	Box          string   `json:"box"`
	Workspace    string   `json:"workspace"`
	Profile      string   `json:"profile"`
	Network      string   `json:"network"`
	Allow        []string `json:"allow"`
	Harnesses    []string `json:"harnesses"`
	Tools        []string `json:"tools"`
	ReadOnly     []string `json:"readonly"`
	Memory       string   `json:"memory"`
	URL          string   `json:"url"`
	API          string   `json:"api"`
	KeyEnv       string   `json:"keyEnv"`
	BoardURL     string   `json:"boardUrl"`
	BoardKeyEnv  string   `json:"boardKeyEnv"`
	BoardKeyFile string   `json:"boardKeyFile"`
}

// UpdateBoxRequest edits only fields explicitly changed in the UI.
type UpdateBoxRequest struct {
	Box             string   `json:"box"`
	Network         string   `json:"network,omitempty"`
	Allow           []string `json:"allow,omitempty"`
	SetAllow        bool     `json:"setAllow"`
	Tools           []string `json:"tools,omitempty"`
	SetTools        bool     `json:"setTools"`
	Memory          string   `json:"memory,omitempty"`
	BoardURL        string   `json:"boardUrl,omitempty"`
	BoardKeyEnv     string   `json:"boardKeyEnv,omitempty"`
	BoardKeyFile    string   `json:"boardKeyFile,omitempty"`
	ClearBoard      bool     `json:"clearBoard"`
	HermesAutoStart *bool    `json:"hermesAutoStart,omitempty"`
	PlanOnly        bool     `json:"planOnly"`
}

// SetEngineRequest updates only [engine] in ezbx.toml.
type SetEngineRequest struct {
	URL               string `json:"url,omitempty"`
	API               string `json:"api,omitempty"`
	KeyEnv            string `json:"keyEnv,omitempty"`
	DefaultModel      string `json:"defaultModel,omitempty"`
	ClearKeyEnv       bool   `json:"clearKeyEnv"`
	ClearDefaultModel bool   `json:"clearDefaultModel"`
	PlanOnly          bool   `json:"planOnly"`
}

// findEzbxBinary locates ezbx beside the GUI, in the repo root (dev), or on PATH.
func findEzbxBinary() string {
	name := "ezbx"
	if runtime.GOOS == "windows" {
		name = "ezbx.exe"
	}
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), name)
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	if wd, err := os.Getwd(); err == nil {
		for _, rel := range []string{filepath.Join(wd, name), filepath.Join(wd, "..", name)} {
			if _, err := os.Stat(rel); err == nil {
				return rel
			}
		}
	}
	if p, err := exec.LookPath("ezbx"); err == nil {
		return p
	}
	return name
}

func runCLI(ctx context.Context, bin string, timeout time.Duration, args ...string) CLIResult {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	runErr := cmd.Run()
	return parseEnvelope(out.Bytes(), errOut.String(), runErr)
}

func parseEnvelope(stdout []byte, stderr string, runErr error) CLIResult {
	trimmed := bytes.TrimSpace(stdout)
	if len(trimmed) > 0 {
		var env Envelope
		if json.Unmarshal(trimmed, &env) == nil && env.ContractVersion > 0 {
			res := CLIResult{OK: env.OK}
			if len(env.Data) > 0 {
				var parsed any
				if json.Unmarshal(env.Data, &parsed) == nil {
					res.Data = parsed
				}
			}
			if env.Error != nil {
				res.Code = env.Error.Code
				res.Error = env.Error.Message
			}
			return res
		}
		var raw any
		if json.Unmarshal(trimmed, &raw) == nil {
			res := CLIResult{OK: runErr == nil, Data: raw}
			if runErr != nil {
				res.Error = firstNonEmpty(strings.TrimSpace(stderr), runErr.Error())
			}
			return res
		}
	}
	if runErr != nil {
		msg := firstNonEmpty(strings.TrimSpace(stderr), strings.TrimSpace(string(trimmed)), runErr.Error())
		return CLIResult{OK: false, Code: "internal_error", Error: msg}
	}
	return CLIResult{OK: true, Output: strings.TrimSpace(string(trimmed))}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func buildCreateArgs(req CreateBoxRequest) []string {
	args := []string{"create", "--box", req.Box, "--workspace", req.Workspace, "--json"}
	if req.Profile != "" {
		args = append(args, "--profile", req.Profile)
	}
	if req.Network != "" {
		args = append(args, "--network", req.Network)
	}
	for _, h := range req.Allow {
		if h = strings.TrimSpace(h); h != "" {
			args = append(args, "--allow", h)
		}
	}
	if len(req.Harnesses) > 0 {
		args = append(args, "--harness", strings.Join(req.Harnesses, ","))
	}
	if len(req.Tools) > 0 {
		args = append(args, "--tools", strings.Join(req.Tools, ","))
	}
	for _, ro := range req.ReadOnly {
		if ro = strings.TrimSpace(ro); ro != "" {
			args = append(args, "--readonly", ro)
		}
	}
	if req.Memory != "" {
		args = append(args, "--memory", req.Memory)
	}
	if req.URL != "" {
		args = append(args, "--url", req.URL)
	}
	if req.API != "" {
		args = append(args, "--api", req.API)
	}
	if req.KeyEnv != "" {
		args = append(args, "--key-env", req.KeyEnv)
	}
	if req.BoardURL != "" {
		args = append(args, "--board-url", req.BoardURL)
		if req.BoardKeyFile != "" {
			args = append(args, "--board-key-file", req.BoardKeyFile)
		} else if req.BoardKeyEnv != "" {
			args = append(args, "--board-key-env", req.BoardKeyEnv)
		}
	}
	return args
}

func buildBoxUpdateArgs(req UpdateBoxRequest) []string {
	args := []string{"box", "update", "--box", req.Box, "--json"}
	if req.Network != "" {
		args = append(args, "--network", req.Network)
	}
	if req.SetAllow {
		if len(req.Allow) == 0 {
			args = append(args, "--clear-allow")
		} else {
			for _, h := range req.Allow {
				if h = strings.TrimSpace(h); h != "" {
					args = append(args, "--allow", h)
				}
			}
		}
	}
	if req.SetTools {
		if len(req.Tools) == 0 {
			args = append(args, "--tools", "none")
		} else {
			args = append(args, "--tools", strings.Join(req.Tools, ","))
		}
	}
	if req.Memory != "" {
		args = append(args, "--memory", req.Memory)
	}
	if req.ClearBoard {
		args = append(args, "--clear-board")
	} else if req.BoardURL != "" || req.BoardKeyEnv != "" || req.BoardKeyFile != "" {
		if req.BoardURL != "" {
			args = append(args, "--board-url", req.BoardURL)
		}
		if req.BoardKeyFile != "" {
			args = append(args, "--board-key-file", req.BoardKeyFile)
		} else if req.BoardKeyEnv != "" {
			args = append(args, "--board-key-env", req.BoardKeyEnv)
		}
	}
	if req.HermesAutoStart != nil {
		if *req.HermesAutoStart {
			args = append(args, "--hermes-autostart")
		} else {
			args = append(args, "--no-hermes-autostart")
		}
	}
	if req.PlanOnly {
		args = append(args, "--plan")
	}
	return args
}

func buildEngineSetArgs(req SetEngineRequest) []string {
	args := []string{"engine", "set", "--json"}
	if req.URL != "" {
		args = append(args, "--url", req.URL)
	}
	if req.API != "" {
		args = append(args, "--api", req.API)
	}
	if req.ClearKeyEnv {
		args = append(args, "--clear-key-env")
	} else if req.KeyEnv != "" {
		args = append(args, "--key-env", req.KeyEnv)
	}
	if req.ClearDefaultModel {
		args = append(args, "--clear-default-model")
	} else if req.DefaultModel != "" {
		args = append(args, "--default-model", req.DefaultModel)
	}
	if req.PlanOnly {
		args = append(args, "--plan")
	}
	return args
}

func streamEventLines(ctx context.Context, bin, boxName string, onLine func(string)) error {
	args := []string{"events", "--jsonl"}
	if boxName != "" {
		args = append(args, "--box", boxName)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting ezbx events: %w", err)
	}
	sc := bufio.NewScanner(pipe)
	sc.Buffer(make([]byte, 4096), 256<<10)
	for sc.Scan() {
		onLine(sc.Text())
	}
	err = cmd.Wait()
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil
	}
	return err
}

func boxArgs(verb, boxName string, extra ...string) []string {
	args := []string{verb}
	if boxName != "" {
		args = append(args, "--box", boxName)
	}
	return append(args, extra...)
}

func linesArg(n int) string {
	if n < 1 {
		n = 50
	}
	if n > 500 {
		n = 500
	}
	return strconv.Itoa(n)
}
