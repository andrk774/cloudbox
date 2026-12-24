//go:build !linux && !windows

package main

func trayAvailable() bool { return true }
