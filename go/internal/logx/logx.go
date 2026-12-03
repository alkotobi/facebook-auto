// Package logx provides lightweight, timestamped progress logging that is
// always written to stderr and can also be streamed to the GUI. It is meant for
// following long-running work (ChatGPT generation, publishing) and spotting
// when a step is stuck.
package logx

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

const ringSize = 500

var (
	mu      sync.Mutex
	out     io.Writer = os.Stderr
	started           = time.Now()
	ring    []string
	subs    = map[int]chan string{}
	subSeq  int
)

// SetOutput changes where verbose lines are written (defaults to stderr).
func SetOutput(w io.Writer) {
	mu.Lock()
	defer mu.Unlock()
	if w == nil {
		w = io.Discard
	}
	out = w
}

// Enabled reports whether verbose logging is active. It is on unless
// FACEBOOK_AUTO_VERBOSE is explicitly set to 0/false/no.
func Enabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("FACEBOOK_AUTO_VERBOSE"))) {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

// Vf writes a timestamped progress line, e.g. "[12:00:03 +1.4s] step".
func Vf(format string, args ...any) {
	if !Enabled() {
		return
	}
	line := fmt.Sprintf("[%s +%s] %s", time.Now().Format("15:04:05"), time.Since(started).Round(100*time.Millisecond), fmt.Sprintf(format, args...))
	mu.Lock()
	if out != nil {
		fmt.Fprintln(out, line)
	}
	ring = append(ring, line)
	if len(ring) > ringSize {
		ring = ring[len(ring)-ringSize:]
	}
	for _, ch := range subs {
		select {
		case ch <- line:
		default:
		}
	}
	mu.Unlock()
}

// Snapshot returns the buffered recent log lines.
func Snapshot() []string {
	mu.Lock()
	defer mu.Unlock()
	cp := make([]string, len(ring))
	copy(cp, ring)
	return cp
}

// Subscribe returns a channel of new log lines and an unsubscribe function.
func Subscribe() (<-chan string, func()) {
	mu.Lock()
	defer mu.Unlock()
	subSeq++
	id := subSeq
	ch := make(chan string, 256)
	subs[id] = ch
	return ch, func() {
		mu.Lock()
		if c, ok := subs[id]; ok {
			delete(subs, id)
			close(c)
		}
		mu.Unlock()
	}
}

// Heartbeat periodically logs that a labelled operation is still running so a
// stalled step is obvious from the progress output.
type Heartbeat struct {
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

// StartHeartbeat begins logging "<label> still running... Ns elapsed" every
// interval. Call Stop when the operation finishes.
func StartHeartbeat(label string, interval time.Duration) *Heartbeat {
	if !Enabled() {
		return nil
	}
	if interval <= 0 {
		interval = 15 * time.Second
	}
	h := &Heartbeat{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(h.done)
		begin := time.Now()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-h.stop:
				return
			case <-t.C:
				Vf("%s still running... %s elapsed", label, time.Since(begin).Round(time.Second))
			}
		}
	}()
	return h
}

// Stop ends the heartbeat. Safe to call on nil and multiple times.
func (h *Heartbeat) Stop() {
	if h == nil {
		return
	}
	h.once.Do(func() {
		close(h.stop)
		<-h.done
	})
}

// LineWriter streams subprocess output line by line into the verbose log.
type LineWriter struct {
	prefix string
	mu     sync.Mutex
	buf    []byte
}

// NewLineWriter returns a writer that logs each complete line with a prefix.
func NewLineWriter(prefix string) *LineWriter {
	return &LineWriter{prefix: prefix}
}

func (w *LineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:i]), "\r")
		w.buf = w.buf[i+1:]
		if strings.TrimSpace(line) != "" {
			Vf("%s: %s", w.prefix, line)
		}
	}
	return len(p), nil
}

// Flush logs any trailing partial line.
func (w *LineWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if s := strings.TrimSpace(string(w.buf)); s != "" {
		Vf("%s: %s", w.prefix, s)
	}
	w.buf = nil
}
