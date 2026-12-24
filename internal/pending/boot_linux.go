package pending

import (
	"os"
	"strings"
)

// currentBoot identifies the running boot, "" when it cannot be told.
func currentBoot() string {
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(id))
}
