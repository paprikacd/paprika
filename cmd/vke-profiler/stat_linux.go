//go:build linux

package main

import "syscall"

// statDevice returns the filesystem device identifier, which Linux already reports as uint64.
func statDevice(stat *syscall.Stat_t) uint64 {
	return stat.Dev
}
