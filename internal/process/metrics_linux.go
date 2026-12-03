package process

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"
	"unsafe"
)

const (
	// defaultClockTicks is USER_HZ on practically every Linux system.
	defaultClockTicks = 100
	// atClkTck is the auxiliary vector entry behind sysconf(_SC_CLK_TCK).
	atClkTck = 17
)

// clockTicks reads sysconf(_SC_CLK_TCK) from the auxiliary vector, which works
// without cgo.
var clockTicks = sync.OnceValue(func() float64 {
	auxv, err := os.ReadFile("/proc/self/auxv")
	if err != nil {
		return defaultClockTicks
	}
	word := int(unsafe.Sizeof(uintptr(0)))
	read := func(b []byte) uint64 {
		if word == 4 {
			return uint64(binary.NativeEndian.Uint32(b))
		}
		return binary.NativeEndian.Uint64(b)
	}
	for i := 0; i+2*word <= len(auxv); i += 2 * word {
		if read(auxv[i:]) == atClkTck {
			if v := read(auxv[i+word:]); v > 0 {
				return float64(v)
			}
		}
	}
	return defaultClockTicks
})

// sampler measures one process. It is not safe for concurrent use.
type sampler struct {
	pid       int
	lastTicks uint64
	lastTime  time.Time
}

// newSampler measures a process that was started at the given time.
func newSampler(pid int, started time.Time) *sampler {
	return &sampler{pid: pid, lastTime: started}
}

func (s *sampler) sample() (Metrics, error) {
	ticks, err := readCPUTicks(s.pid)
	if err != nil {
		return Metrics{}, err
	}
	rss, err := readRSS(s.pid)
	if err != nil {
		return Metrics{}, err
	}
	now := time.Now()
	m := Metrics{MemoryBytes: rss}
	if elapsed := now.Sub(s.lastTime).Seconds(); elapsed > 0 && ticks >= s.lastTicks {
		m.CPUPercent = float64(ticks-s.lastTicks) / clockTicks() / elapsed * 100
	}
	s.lastTicks, s.lastTime = ticks, now
	return m, nil
}

// readCPUTicks returns utime + stime of /proc/<pid>/stat.
func readCPUTicks(pid int) (uint64, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, fmt.Errorf("read process stat: %w", err)
	}
	return parseCPUTicks(data)
}

func parseCPUTicks(stat []byte) (uint64, error) {
	// The command name in parentheses may itself contain spaces and
	// parentheses, so count fields from the last closing one. The first field
	// after it is number 3 (state); utime and stime are numbers 14 and 15.
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 {
		return 0, errors.New("parse process stat: no command name")
	}
	fields := bytes.Fields(stat[end+1:])
	if len(fields) < 13 {
		return 0, errors.New("parse process stat: too few fields")
	}
	var total uint64
	for _, f := range fields[11:13] {
		v, err := strconv.ParseUint(string(f), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("parse process stat: %w", err)
		}
		total += v
	}
	return total, nil
}

// readRSS returns the resident set size from /proc/<pid>/statm.
func readRSS(pid int) (uint64, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/statm")
	if err != nil {
		return 0, fmt.Errorf("read process statm: %w", err)
	}
	fields := bytes.Fields(data)
	if len(fields) < 2 {
		return 0, errors.New("parse process statm: too few fields")
	}
	pages, err := strconv.ParseUint(string(fields[1]), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse process statm: %w", err)
	}
	return pages * uint64(os.Getpagesize()), nil
}
