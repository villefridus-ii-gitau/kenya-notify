// Package id generates short, collision-resistant identifiers for records.
//
// IDs are not secrets, but they are generated with crypto/rand when available
// so they cannot be predicted from a timestamp or a weak PRNG. If the system
// entropy source fails, a process-local atomic counter is used as a fallback
// so notification delivery is not brought down by an entropy outage.
package id

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"sync/atomic"
	"time"
)

var fallback atomic.Uint64

// New returns prefix + "_" + 16 hex characters.
func New(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return prefix + "_" + hex.EncodeToString(b[:])
	}
	// Last-resort fallback: time + monotonic counter (unique within a process).
	n := uint64(time.Now().UnixNano())<<20 | (fallback.Add(1) & 0xFFFFF)
	return prefix + "_" + strconv.FormatUint(n, 16)
}
