// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

func credSupported() bool               { return false }
func credWrite(_, _ string) error       { return errCredUnsupported }
func credRead(_ string) (string, error) { return "", errCredUnsupported }
func credExists(_ string) (bool, error) { return false, nil }
func credDelete(_ string) error         { return errCredUnsupported }
