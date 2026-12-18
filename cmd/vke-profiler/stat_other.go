//go:build !linux

package main

import "syscall"

// statDevice returns the filesystem device identifier. Darwin and the BSDs report it as a signed 32-bit value.
func statDevice(stat *syscall.Stat_t) uint64 {
	return uint64(stat.Dev) //nolint:gosec // Filesystem device identifiers are nonnegative.
}
