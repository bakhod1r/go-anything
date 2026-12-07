package garuntime

import (
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"time"
)

// PinEnv is the variable that pins the clock and the random numbers, in the
// form "2026-01-01T00:00:00Z;seed=1".
const PinEnv = "GO_ANYTHING_PIN_CLOCK"

// pinned parses the pin setting. ok is false when the clock is not pinned.
func pinned(value string) (t time.Time, seed uint64, ok bool) {
	if value == "" {
		return time.Time{}, 0, false
	}
	stamp, rest, _ := strings.Cut(value, ";")
	t, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return time.Time{}, 0, false
	}
	seed = 1
	if s, found := strings.CutPrefix(rest, "seed="); found {
		if n, err := strconv.ParseUint(s, 10, 64); err == nil {
			seed = n
		}
	}
	return t, seed, true
}

// Now is the current time, or the pinned time when GO_ANYTHING_PIN_CLOCK is set.
func Now() time.Time {
	if t, _, ok := pinned(os.Getenv(PinEnv)); ok {
		return t
	}
	return time.Now()
}

// Rand is a source of random numbers in [0, 1). With the clock pinned it
// repeats the same sequence on every run: the mulberry32 generator that the
// Node.js driver uses for Math.random, so a port of a pinned unit can match it.
type Rand struct {
	pinned bool
	state  uint32
	r      *rand.Rand
}

// NewRand returns a Rand that honours GO_ANYTHING_PIN_CLOCK. Each Rand starts
// the sequence again, like the drivers do for every call.
func NewRand() *Rand {
	if _, seed, ok := pinned(os.Getenv(PinEnv)); ok {
		return &Rand{pinned: true, state: uint32(seed)} //nolint:gosec // the seed is reduced to 32 bits on purpose
	}
	return &Rand{r: rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))} //nolint:gosec // not for security
}

// Float64 returns the next number in [0, 1).
func (r *Rand) Float64() float64 {
	if !r.pinned {
		return r.r.Float64()
	}
	r.state += 0x6d2b79f5
	t := r.state
	t = (t ^ (t >> 15)) * (t | 1)
	t ^= t + (t^(t>>7))*(t|61)
	return float64(t^(t>>14)) / 4294967296
}
