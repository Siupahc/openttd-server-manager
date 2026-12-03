package process

import (
	"bytes"
	"strings"
)

// MaxLineLength is the longest line, in bytes, delivered to OnOutput in one
// piece. Longer lines are delivered as several consecutive pieces.
const MaxLineLength = 64 << 10

// lineWriter splits a byte stream into lines. It never fails, so a child can
// never be blocked or killed by its own output. It is not safe for concurrent
// use.
type lineWriter struct {
	emit func(line string)
	buf  []byte
	// split records that the last emitted piece was cut at MaxLineLength, so
	// that a newline following it exactly does not produce an empty line.
	split bool
}

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		chunk := p
		if i >= 0 {
			chunk = p[:i]
		}
		for len(w.buf)+len(chunk) > MaxLineLength {
			take := MaxLineLength - len(w.buf)
			w.buf = append(w.buf, chunk[:take]...)
			chunk = chunk[take:]
			w.send()
			w.split = true
		}
		w.buf = append(w.buf, chunk...)
		if i < 0 {
			break
		}
		if len(w.buf) > 0 || !w.split {
			w.send()
		}
		w.split = false
		p = p[i+1:]
	}
	return n, nil
}

// flush delivers a final line that was not terminated by a newline.
func (w *lineWriter) flush() {
	if len(w.buf) > 0 {
		w.send()
	}
}

func (w *lineWriter) send() {
	line := strings.TrimRight(string(w.buf), "\r")
	w.buf = w.buf[:0]
	w.emit(line)
}
