// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

const BoardPort = "8001"

// Board is the one host MCP endpoint a box may reach through its gateway.
// Set either KeyEnv (an environment variable name) or KeyFile (a host file
// holding the token), never both.
type Board struct {
	URL     string `toml:"url"`
	KeyEnv  string `toml:"key_env"`
	KeyFile string `toml:"key_file"`
}

func (b Board) Check() error {
	if _, err := BoardURL(b.URL); err != nil {
		return err
	}
	hasEnv := b.KeyEnv != ""
	hasFile := b.KeyFile != ""
	switch {
	case hasEnv && hasFile:
		return errors.New("set either key_env or key_file for the board token, not both")
	case !hasEnv && !hasFile:
		return errors.New("set key_env (an environment variable name) or key_file (a private token file) for the board token")
	case hasEnv && !envNameRE.MatchString(b.KeyEnv):
		return errors.New("key_env must name an environment variable holding the board token")
	case hasFile:
		if strings.TrimSpace(b.KeyFile) == "" || strings.ContainsAny(b.KeyFile, "\x00\r\n") {
			return errors.New("key_file must be a path to a private file holding the board token")
		}
		if !strings.HasPrefix(b.KeyFile, "~/") && !strings.HasPrefix(b.KeyFile, `~\`) && !isAbsPath(b.KeyFile) {
			return errors.New("key_file must be a full path, or start with ~")
		}
	}
	return nil
}

// isAbsPath checks Unix and Windows absolute paths so config checks behave
// consistently on every platform.
func isAbsPath(p string) bool {
	if strings.HasPrefix(p, "/") {
		return true
	}
	return len(p) >= 3 && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) &&
		p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

// KeySource reports which board credential source is configured: "key_env",
// "key_file", or "".
func (b Board) KeySource() string {
	switch {
	case b.KeyEnv != "":
		return "key_env"
	case b.KeyFile != "":
		return "key_file"
	default:
		return ""
	}
}

var boardPathRE = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)+$`)

// BoardURL accepts one unambiguous MCP endpoint on host loopback, the
// Docker Desktop host alias, or a private IPv4 address. Startup checks which
// addresses the Docker host uses.
func BoardURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") ||
		u.RawPath != "" || !boardPathRE.MatchString(u.Path) || path.Clean(u.Path) != u.Path ||
		(u.Scheme != "http" && u.Scheme != "https") || u.String() != raw {
		return nil, errors.New("url must be an exact HTTP(S) endpoint such as http://127.0.0.1:18081/mcp")
	}
	if p := u.Port(); p != "" || strings.HasSuffix(u.Host, ":") {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != p {
			return nil, errors.New("url has an invalid port")
		}
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return u, nil
	}
	if strings.EqualFold(u.Hostname(), "host.docker.internal") {
		return u, nil
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return nil, errors.New("url must use loopback or a private IPv4 Docker bridge address")
	}
	return u, nil
}

func BoardEndpoint(path string) string { return "http://gateway:" + BoardPort + path }
