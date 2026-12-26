// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2
	credErrNotFound         = syscall.Errno(1168)
)

var (
	advapi32        = syscall.NewLazyDLL("advapi32.dll")
	procCredWriteW  = advapi32.NewProc("CredWriteW")
	procCredReadW   = advapi32.NewProc("CredReadW")
	procCredDeleteW = advapi32.NewProc("CredDeleteW")
	procCredFree    = advapi32.NewProc("CredFree")
)

type winCredential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        syscall.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

func credSupported() bool { return true }

func credWrite(target, secret string) error {
	tPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	userPtr, err := syscall.UTF16PtrFromString("ezbx")
	if err != nil {
		return err
	}
	blob := []byte(secret)
	var blobPtr *byte
	if len(blob) > 0 {
		blobPtr = &blob[0]
	}
	c := winCredential{
		Type:               credTypeGeneric,
		TargetName:         tPtr,
		UserName:           userPtr,
		CredentialBlobSize: uint32(len(blob)),
		CredentialBlob:     blobPtr,
		Persist:            credPersistLocalMachine,
	}
	r1, _, callErr := procCredWriteW.Call(uintptr(unsafe.Pointer(&c)), 0)
	if r1 == 0 {
		return fmt.Errorf("CredWriteW failed: %w", callErr)
	}
	return nil
}

func credRead(target string) (string, error) {
	tPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return "", err
	}
	var credPtr *winCredential
	r1, _, callErr := procCredReadW.Call(
		uintptr(unsafe.Pointer(tPtr)),
		credTypeGeneric,
		0,
		uintptr(unsafe.Pointer(&credPtr)),
	)
	if r1 == 0 {
		return "", fmt.Errorf("CredReadW failed: %w", callErr)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(credPtr)))
	if credPtr.CredentialBlobSize == 0 || credPtr.CredentialBlob == nil {
		return "", nil
	}
	raw := unsafe.Slice(credPtr.CredentialBlob, int(credPtr.CredentialBlobSize))
	out := make([]byte, len(raw))
	copy(out, raw)
	return string(out), nil
}

func credExists(target string) (bool, error) {
	tPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return false, err
	}
	var credPtr *winCredential
	r1, _, callErr := procCredReadW.Call(
		uintptr(unsafe.Pointer(tPtr)),
		credTypeGeneric,
		0,
		uintptr(unsafe.Pointer(&credPtr)),
	)
	if r1 == 0 {
		if errors.Is(callErr, credErrNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("CredReadW failed: %w", callErr)
	}
	procCredFree.Call(uintptr(unsafe.Pointer(credPtr)))
	return true, nil
}

func credDelete(target string) error {
	tPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	r1, _, callErr := procCredDeleteW.Call(
		uintptr(unsafe.Pointer(tPtr)),
		credTypeGeneric,
		0,
	)
	if r1 == 0 {
		if errors.Is(callErr, credErrNotFound) {
			return nil
		}
		return fmt.Errorf("CredDeleteW failed: %w", callErr)
	}
	return nil
}
