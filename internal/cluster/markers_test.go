package cluster

import (
	"strings"
	"testing"
)

func TestMarkerFilterAcrossChunks(t *testing.T) {
	stream := "a\x1b]6973;tok;R\x07b\x1b]6973;tok;C\x07out\r\n\x1b]6973;tok;D;3;ls -l\x07$ " +
		"\x1b]6973;other;C\x07\x1b]0;title\x07end\x1b"
	for size := 1; size <= len(stream); size++ {
		f := markerFilter{tok: "tok"}
		var data strings.Builder
		var marks []marker
		for i := 0; i < len(stream); i += size {
			f.feed([]byte(stream[i:min(len(stream), i+size)]),
				func(b []byte) { data.Write(b) },
				func(m marker) { marks = append(marks, m) })
		}
		want := "about\r\n$ \x1b]6973;other;C\x07\x1b]0;title\x07end"
		if data.String() != want {
			t.Fatalf("chunk %d: data %q", size, data.String())
		}
		if string(f.pending) != "\x1b" {
			t.Fatalf("chunk %d: pending %q", size, f.pending)
		}
		if len(marks) != 3 || marks[0].kind != 'R' || marks[1].kind != 'C' || marks[2].kind != 'D' ||
			marks[2].exit != 3 || marks[2].cmd != "ls -l" {
			t.Fatalf("chunk %d: marks %+v", size, marks)
		}
	}
}

func TestMarkerFilterPassesLongSequences(t *testing.T) {
	f := markerFilter{tok: "tok"}
	var data strings.Builder
	in := "\x1b]6973;" + strings.Repeat("x", maxMarker+10) + "\x07"
	f.feed([]byte(in), func(b []byte) { data.Write(b) }, func(marker) { t.Fatal("unexpected marker") })
	if data.String() != in {
		t.Fatalf("got %q", data.String())
	}
}

func TestNormalize(t *testing.T) {
	a := normalize([]byte("\x1b[1;32mok\x1b[0m  \r\n\r\n progress 10%\rprogress 100%\r\n"))
	b := normalize([]byte("ok\nprogress 100%"))
	if a != b || a != "ok\nprogress 100%" {
		t.Fatalf("%q != %q", a, b)
	}
	ra, rb := diffExcerpts("1\n2\n3\n4", "1\n2\nX\n4")
	if ra != "2\n3\n4" || rb != "2\nX\n4" {
		t.Fatalf("excerpts %q %q", ra, rb)
	}
	if got := tailLines([]byte("a\r\nb\r\n\r\nc\r\n$ "), 3); strings.Join(got, "|") != "b|c|$" {
		t.Fatalf("tail %q", got)
	}
}

func TestRing(t *testing.T) {
	r := ring{max: 10}
	for i := 0; i < 10; i++ {
		r.write([]byte("line\n"))
	}
	if b := r.bytes(); len(b) > 10 || !strings.HasPrefix(string(b), "line") {
		t.Fatalf("ring %q", b)
	}
}
