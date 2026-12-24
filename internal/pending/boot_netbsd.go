package pending

import (
	"encoding/binary"
	"time"

	"golang.org/x/sys/unix"
)

// currentBoot is the running boot, known by its time as on the other BSDs.
// NetBSD reports that as a struct timespec: SysctlTimeval, which the others
// use, would take its nanoseconds for microseconds and put the boot up to 17
// minutes into the future.
func currentBoot() Boot {
	raw, err := unix.SysctlRaw("kern.boottime")
	if err != nil || len(raw) < 8 {
		return Boot{}
	}
	// The seconds come first, in 64 bits on every port.
	return Boot{Began: time.Unix(int64(binary.NativeEndian.Uint64(raw)), 0)}
}
