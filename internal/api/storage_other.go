//go:build !linux

package api

func dataVolume(string) (diskStats, bool) { return diskStats{}, false }
