// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package box

import (
	"errors"
	"fmt"

	"github.com/OranjSvensk/ezbx/v2/internal/config"
)

// Error codes of the runtime contract (docs/runtime-contract.md). A refusal
// carries one so a caller can act on it without reading the message.
const (
	CodeDockerUnavailable = "docker_unavailable"
	CodeImageMismatch     = "image_mismatch"
	CodeAlreadyRunning    = "box_already_running"
	CodeNotRunning        = "box_not_running"
	// Added with the error-codes-v2 feature.
	CodeConfigInvalid     = "config_invalid"     // ezbx.toml is missing, unreadable or refused
	CodeEngineUnavailable = "engine_unavailable" // nothing answered at [engine].url
	CodeEngineKeyMissing  = "engine_key_missing" // the server wants a key and none usable is set
	CodeEngineKeyRefused  = "engine_key_refused" // the server refused the key
)

// CodedError is an error with a contract error code. Its message is the
// usual plain-English one.
type CodedError struct {
	Code string
	Err  error
}

func (e CodedError) Error() string { return e.Err.Error() }
func (e CodedError) Unwrap() error { return e.Err }

// coded makes a CodedError from a message.
func coded(code, format string, a ...any) error {
	return CodedError{Code: code, Err: fmt.Errorf(format, a...)}
}

// CodeOf is the contract code an error carries, or "" for none.
func CodeOf(err error) string {
	var c CodedError
	if errors.As(err, &c) {
		return c.Code
	}
	var n ErrNotUp
	if errors.As(err, &n) {
		return CodeNotRunning
	}
	var ci *config.InvalidError
	if errors.As(err, &ci) {
		return CodeConfigInvalid
	}
	return ""
}
