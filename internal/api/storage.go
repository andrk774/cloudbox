package api

import "net/http"

type diskStats struct {
	Total     uint64 `json:"total"`
	Used      uint64 `json:"used"`
	Available uint64 `json:"available"`
	Reserved  uint64 `json:"reserved"`
}

func diskUsage(blocks, free, available, blockSize uint64) (diskStats, bool) {
	if blocks == 0 || free > blocks || available > free || blockSize == 0 || blocks > ^uint64(0)/blockSize {
		return diskStats{}, false
	}
	return diskStats{blocks * blockSize, (blocks - free) * blockSize, available * blockSize, (free - available) * blockSize}, true
}

// Only aggregate numbers for the data volume may leave the server.
func (s *Server) storageStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	stats, ok := dataVolume(s.Cfg.DataDir)
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "Нет данных о диске")
		return
	}
	writeJSON(w, http.StatusOK, stats)
}
