package api

import (
	"bytes"
	"encoding/binary"
	"regexp"
	"testing"
	"time"
)

func TestTaskIDsAtSameInstant(t *testing.T) {
	const count = 2000
	now := time.Unix(1_800_000_000, 100)
	type result struct {
		id  string
		err error
	}
	ids := make(chan result, count)
	for i := range count {
		go func() {
			// Supply distinct draws so the test cannot fail by chance in a 32-bit space.
			var entropy [4]byte
			binary.BigEndian.PutUint32(entropy[:], uint32(i))
			id, err := newTaskID(now, bytes.NewReader(entropy[:]))
			ids <- result{id, err}
		}()
	}
	pattern := regexp.MustCompile(`^tsk_1800000000000000100_[0-9a-f]{8}$`)
	seen := make(map[string]bool, count)
	for range count {
		r := <-ids
		if r.err != nil || !pattern.MatchString(r.id) || seen[r.id] {
			t.Fatalf("unexpected or repeated task ID %q (err=%v)", r.id, r.err)
		}
		seen[r.id] = true
	}
}
