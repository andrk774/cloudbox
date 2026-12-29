//go:build !darwin && !linux && !windows

package syncclient

import "errors"

func availableBytes(dir string) (uint64, error) {
	return 0, errors.New("контроль свободного места на этой платформе недоступен")
}
