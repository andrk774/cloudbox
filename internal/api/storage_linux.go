package api

import "golang.org/x/sys/unix"

func dataVolume(path string) (diskStats, bool) {
	var v unix.Statfs_t
	if err := unix.Statfs(path, &v); err != nil || v.Bsize <= 0 {
		return diskStats{}, false
	}
	return diskUsage(v.Blocks, v.Bfree, v.Bavail, uint64(v.Bsize))
}
