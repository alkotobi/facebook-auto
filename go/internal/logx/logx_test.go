package logx

import (
	"bytes"
	"strings"
	"testing"
)

func TestVfWritesAndBuffers(t *testing.T) {
	t.Setenv("FACEBOOK_AUTO_VERBOSE", "")
	var buf bytes.Buffer
	SetOutput(&buf)
	t.Cleanup(func() { SetOutput(nil) })

	Vf("hello %d", 42)

	if !strings.Contains(buf.String(), "hello 42") {
		t.Fatalf("output missing message: %q", buf.String())
	}
	snap := Snapshot()
	if len(snap) == 0 || !strings.Contains(snap[len(snap)-1], "hello 42") {
		t.Fatalf("snapshot missing message: %v", snap)
	}
}

func TestLineWriterSplitsLines(t *testing.T) {
	t.Setenv("FACEBOOK_AUTO_VERBOSE", "")
	var buf bytes.Buffer
	SetOutput(&buf)
	t.Cleanup(func() { SetOutput(nil) })

	w := NewLineWriter("proc")
	if _, err := w.Write([]byte("first\nsecond\npart")); err != nil {
		t.Fatal(err)
	}
	w.Flush()

	out := buf.String()
	for _, want := range []string{"proc: first", "proc: second", "proc: part"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q: %q", want, out)
		}
	}
}

func TestDisabled(t *testing.T) {
	t.Setenv("FACEBOOK_AUTO_VERBOSE", "0")
	var buf bytes.Buffer
	SetOutput(&buf)
	t.Cleanup(func() { SetOutput(nil) })

	Vf("should not appear")
	if buf.Len() != 0 {
		t.Fatalf("expected no output when disabled, got %q", buf.String())
	}
}
