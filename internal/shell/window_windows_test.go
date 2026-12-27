package shell

import (
	"testing"
	"time"
)

// 滑块一直在进度条之内，并且从左走到右。
func TestBarStaysInside(t *testing.T) {
	last := -1.0
	for ms := 0; ms < 1200; ms += 10 {
		from, to := barAt(time.Duration(ms) * time.Millisecond)
		if from < 0 || to > 1 || from > to {
			t.Fatalf("%d ms: %v to %v", ms, from, to)
		}
		if to < last {
			t.Fatalf("%d ms: moved back from %v to %v", ms, last, to)
		}
		last = to
	}
}
