// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestHermesCLIValidation(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"hermes", "bogus", "--json"}, &out, &errOut); code != 2 || !strings.Contains(out.String(), `"code":"invalid_args"`) {
		t.Fatalf("bad verb: %d %s / %s", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"hermes", "logs", "--lines", "999", "--json"}, &out, &errOut); code != 2 || !strings.Contains(out.String(), `"code":"invalid_args"`) {
		t.Fatalf("bad lines: %d %s / %s", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"hermes", "status", "extra", "--json"}, &out, &errOut); code != 2 || !strings.Contains(out.String(), `"code":"invalid_args"`) {
		t.Fatalf("extra arg: %d %s / %s", code, out.String(), errOut.String())
	}
}
