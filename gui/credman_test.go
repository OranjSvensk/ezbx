// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestBoardCredTargetValidation(t *testing.T) {
	if got, err := boardCredTarget("main"); err != nil || got != "ezbx:board:main" {
		t.Fatalf("valid target: got %q, err %v", got, err)
	}
	for _, bad := range []string{"", "UPPER", "../x", "a b", "has:colon"} {
		if _, err := boardCredTarget(bad); err == nil {
			t.Errorf("expected invalid box name %q to be rejected", bad)
		}
	}
}

func TestBoardCredRoundTripAndSync(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows Credential Manager test")
	}
	box := fmt.Sprintf("ezbxtest-%d", time.Now().UnixNano())
	target, err := boardCredTarget(box)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = credDelete(target) })

	if res := boardKeyCredSave(box, "example-board-token-value"); !res.OK {
		t.Fatalf("save failed: %+v", res)
	}
	status := boardKeyCredStatus(box)
	if !status.OK {
		t.Fatalf("status failed: %+v", status)
	}
	m := status.Data.(map[string]any)
	if stored, _ := m["stored"].(bool); !stored {
		t.Fatalf("expected stored=true, got %+v", m)
	}
	// Never echo the secret back in status or save results.
	if strings.Contains(fmt.Sprint(status), "example-board-token-value") {
		t.Fatalf("status leaked secret: %+v", status)
	}

	dest := filepath.Join(t.TempDir(), "board.token")
	if syncRes := boardKeyCredSyncFile(box, dest); !syncRes.OK {
		t.Fatalf("sync failed: %+v", syncRes)
	}
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != "example-board-token-value" {
		t.Fatalf("synced file mismatch: err=%v data=%q", err, string(data))
	}

	if delRes := boardKeyCredDelete(box); !delRes.OK {
		t.Fatalf("delete failed: %+v", delRes)
	}
	after, _ := credExists(target)
	if after {
		t.Fatalf("expected credential to be deleted")
	}
}
