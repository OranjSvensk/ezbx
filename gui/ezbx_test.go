// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"strings"
	"testing"
)

func TestParseEnvelopeAndArgs(t *testing.T) {
	okRes := parseEnvelope([]byte(`{"ok":true,"box":"main","contractVersion":1,"data":{"state":"running"}}`), "", nil)
	if !okRes.OK || okRes.Error != "" {
		t.Fatalf("expected ok result: %+v", okRes)
	}
	errRes := parseEnvelope([]byte(`{"ok":false,"contractVersion":1,"error":{"code":"config_invalid","message":"bad toml"}}`), "", errors.New("exit 1"))
	if errRes.OK || errRes.Code != "config_invalid" || errRes.Error != "bad toml" {
		t.Fatalf("expected contract error: %+v", errRes)
	}
	rawRes := parseEnvelope([]byte(`{"checks":[{"name":"Docker","status":"pass"}]}`), "", nil)
	if !rawRes.OK || rawRes.Data == nil {
		t.Fatalf("expected raw JSON passthrough: %+v", rawRes)
	}

	create := strings.Join(buildCreateArgs(CreateBoxRequest{
		Box: "ada", Workspace: "/w/ada", Profile: "offline", Network: "allow",
		Allow: []string{"pypi.org"}, Harnesses: []string{"pi", "hermes"}, Tools: []string{"pack:coding"},
		BoardURL: "http://127.0.0.1:18087/mcp", BoardKeyFile: "/secrets/board.key",
	}), " ")
	for _, want := range []string{"--box ada", "--workspace /w/ada", "--board-key-file /secrets/board.key", "--harness pi,hermes", "--tools pack:coding"} {
		if !strings.Contains(create, want) {
			t.Errorf("missing %q in %q", want, create)
		}
	}

	auto := true
	upd := strings.Join(buildBoxUpdateArgs(UpdateBoxRequest{
		Box: "ada", Tools: []string{}, SetTools: true, HermesAutoStart: &auto, PlanOnly: true,
	}), " ")
	for _, want := range []string{"box update", "--tools none", "--hermes-autostart", "--plan"} {
		if !strings.Contains(upd, want) {
			t.Errorf("missing %q in %q", want, upd)
		}
	}

	eng := strings.Join(buildEngineSetArgs(SetEngineRequest{
		URL: "http://127.0.0.1:1234", ClearKeyEnv: true, PlanOnly: true,
	}), " ")
	for _, want := range []string{"engine set", "--url http://127.0.0.1:1234", "--clear-key-env", "--plan"} {
		if !strings.Contains(eng, want) {
			t.Errorf("missing %q in %q", want, eng)
		}
	}
}
