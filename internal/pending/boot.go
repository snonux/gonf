package pending

import "strconv"

// bootSlack is how far two boot times may differ and still mean one boot.
// The BSDs derive the boot time from the clock, which gets corrected.
const bootSlack = 5

// sameBoot reports whether a and b, as currentBoot returned them, name the
// same boot. An unknown one ("") matches any: the caller then keeps acting,
// which is the safe side for everything but an action that reboots.
func sameBoot(a, b string) bool {
	if a == "" || b == "" || a == b {
		return true
	}
	x, errX := strconv.ParseInt(a, 10, 64)
	y, errY := strconv.ParseInt(b, 10, 64)
	return errX == nil && errY == nil && x-y <= bootSlack && y-x <= bootSlack
}
