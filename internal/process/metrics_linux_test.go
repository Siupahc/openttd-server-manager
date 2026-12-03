package process

import (
	"os"
	"testing"
	"time"
)

func TestParseCPUTicks(t *testing.T) {
	stat := []byte("42 (a ) b) S 1 2 3 4 5 6 7 8 9 10 111 222 13 14 15\n")
	got, err := parseCPUTicks(stat)
	if err != nil || got != 333 {
		t.Fatalf("ticks = %d, %v; want 333", got, err)
	}
	for _, bad := range []string{"", "1 (x) S 1", "1 (x) S 1 2 3 4 5 6 7 8 9 10 x y"} {
		if _, err := parseCPUTicks([]byte(bad)); err == nil {
			t.Errorf("parse %q succeeded", bad)
		}
	}
}

func TestSampleSelf(t *testing.T) {
	if hz := clockTicks(); hz <= 0 {
		t.Fatalf("clock ticks = %v", hz)
	}
	m, err := newSampler(os.Getpid(), time.Now().Add(-time.Second)).sample()
	if err != nil {
		t.Fatal(err)
	}
	if m.MemoryBytes == 0 || m.CPUPercent < 0 {
		t.Errorf("metrics = %+v", m)
	}
}
