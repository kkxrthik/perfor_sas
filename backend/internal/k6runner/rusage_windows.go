//go:build windows

package k6runner

import "os"

func processPeakMemoryBytes(_ *os.ProcessState) uint64 {
	return 0
}
