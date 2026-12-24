//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package pending

import (
	"strconv"

	"golang.org/x/sys/unix"
)

// currentBoot identifies the running boot by its time in Unix seconds, ""
// when it cannot be told.
func currentBoot() string {
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return ""
	}
	return strconv.FormatInt(int64(tv.Sec), 10)
}
