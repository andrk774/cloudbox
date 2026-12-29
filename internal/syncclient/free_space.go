package syncclient

import (
	"fmt"
	"os"
	"strconv"
)

// The limit is opt-in and measured on the destination volume. Downloads keep
// the old version until verification so do not subtract its size.
func requireFreeSpace(dir string, size int64) error {
	raw := os.Getenv("CLOUDBOX_MIN_FREE_MIB")
	if raw == "" {
		return nil
	}
	mib, err := strconv.ParseUint(raw, 10, 43)
	if err != nil {
		return fmt.Errorf("CLOUDBOX_MIN_FREE_MIB должно быть целым неотрицательным числом")
	}
	if mib == 0 {
		return nil
	}
	free, err := availableBytes(dir)
	if err != nil {
		return fmt.Errorf("невозможно проверить свободное место: %w", err)
	}
	reserve := mib << 20
	if size < 0 || free <= reserve || uint64(size) > free-reserve {
		return fmt.Errorf("передача приостановлена: свободно %d МиБ, резерв %d МиБ", free>>20, mib)
	}
	return nil
}
