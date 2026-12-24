package pending

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// ticksPerSecond is the unit of the times in /proc/<pid>/stat (USER_HZ),
// which is the same on every architecture Go supports.
const ticksPerSecond = 100

// currentBoot is the running boot: the kernel's, and that of process 1. A
// container shares the kernel with its host, but when it reboots it gets a
// new first process.
func currentBoot() Boot {
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return Boot{}
	}
	boot := Boot{ID: strings.TrimSpace(string(id))}
	ticks := initStart()
	if ticks != "" {
		boot.ID += "+" + ticks
	}
	if began := kernelStart(); !began.IsZero() {
		n, _ := strconv.ParseInt(ticks, 10, 64)
		boot.Began = began.Add(time.Duration(n) * time.Second / ticksPerSecond)
	}
	return boot
}

// initStart is when process 1 started, in ticks since the kernel did, or ""
// when /proc hides it.
func initStart() string {
	data, err := os.ReadFile("/proc/1/stat")
	if err != nil {
		return ""
	}
	// It is field 22 of proc_pid_stat(5). Field 2, the name in parentheses,
	// may itself hold spaces and parentheses, so count from its end.
	stat := string(data)
	fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	const start = 22 - 3
	if len(fields) <= start {
		return ""
	}
	return fields[start]
}

// kernelStart is when the kernel started by the current clock, the zero time
// when /proc does not say.
func kernelStart() time.Time {
	stat, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}
	}
	for line := range strings.Lines(string(stat)) {
		if value, ok := strings.CutPrefix(line, "btime "); ok {
			if sec, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil {
				return time.Unix(sec, 0)
			}
		}
	}
	return time.Time{}
}
