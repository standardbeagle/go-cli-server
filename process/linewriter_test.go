package process

import (
	"reflect"
	"testing"
)

// TestLineWriter_CRLFLinesLoseTheirCR pins that a CRLF line reaches the
// callback without its '\r'. Every Windows console program writes CRLF, and
// callers compare and match the line text ("line1", a URL at end of line).
// A CRLF split across writes, and a bare '\r' inside a line, are covered too.
func TestLineWriter_CRLFLinesLoseTheirCR(t *testing.T) {
	var got []string
	lw := newLineWriter(NewRingBuffer(1024), "p", func(_ string, line string) {
		got = append(got, line)
	})

	for _, chunk := range []string{"line1\r\nline2\r", "\nhalf", "way\r\n", "progress 10%\rprogress 20%\n", "lf only\n"} {
		if _, err := lw.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}

	want := []string{"line1", "line2", "halfway", "progress 10%\rprogress 20%", "lf only"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lines = %q, want %q", got, want)
	}
}
