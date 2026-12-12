package logview

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeLog(t *testing.T, lines []string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "sshcab.log")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadNewestFirstAndPaging(t *testing.T) {
	var lines []string
	for i := 0; i < 2500; i++ {
		lvl := "INFO"
		if i%10 == 0 {
			lvl = "WARN"
		}
		lines = append(lines, fmt.Sprintf(`{"time":"2026-12-06T10:00:00Z","level":"%s","msg":"event %d","n":%d}`, lvl, i, i))
	}
	p := writeLog(t, lines)

	page, err := Read(p, Query{Before: -1, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != 1000 || page.Entries[0].Msg != "event 2499" || page.Entries[999].Msg != "event 1500" {
		t.Fatalf("first page: %d %q %q", len(page.Entries), page.Entries[0].Msg, page.Entries[999].Msg)
	}
	if page.Entries[0].Attrs["n"].(float64) != 2499 || page.Entries[0].Time == nil {
		t.Fatalf("attrs: %+v", page.Entries[0])
	}
	seen := 1000
	for page.Next >= 0 {
		page, err = Read(p, Query{Before: page.Next, Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		seen += len(page.Entries)
	}
	if seen != 2500 {
		t.Fatalf("paging returned %d entries", seen)
	}
}

func TestFilters(t *testing.T) {
	p := writeLog(t, []string{
		`{"time":"2026-12-06T10:00:00Z","level":"DEBUG","msg":"noise"}`,
		`{"time":"2026-12-06T10:00:01Z","level":"INFO","msg":"admin logged in","ip":"1.2.3.4"}`,
		`{"time":"2026-12-06T10:00:02Z","level":"WARN","msg":"failed login","ip":"5.6.7.8"}`,
		`not a JSON line`,
		`{"time":"2026-12-06T10:00:04Z","level":"ERROR","msg":"request failed"}`,
	})
	page, _ := Read(p, Query{Before: -1, MinLevel: "WARN"})
	if len(page.Entries) != 2 || page.Entries[0].Level != "ERROR" || page.Entries[1].Msg != "failed login" {
		t.Fatalf("level filter: %+v", page.Entries)
	}
	page, _ = Read(p, Query{Before: -1, Search: "5.6.7"})
	if len(page.Entries) != 1 || page.Entries[0].Attrs["ip"] != "5.6.7.8" {
		t.Fatalf("search: %+v", page.Entries)
	}
	page, _ = Read(p, Query{Before: -1})
	if len(page.Entries) != 4 {
		t.Fatalf("non-JSON lines must be skipped: %+v", page.Entries)
	}
}

func TestMissingFileAndPartialLastLine(t *testing.T) {
	if _, err := Read(filepath.Join(t.TempDir(), "nope.log"), Query{Before: -1}); !errors.Is(err, ErrNoFile) {
		t.Fatalf("want ErrNoFile, got %v", err)
	}
	p := filepath.Join(t.TempDir(), "x.log")
	_ = os.WriteFile(p, []byte(`{"level":"INFO","msg":"a"}`+"\n"+`{"level":"INFO","msg":"b"}`), 0o600) // no trailing newline
	page, _ := Read(p, Query{Before: -1})
	if len(page.Entries) != 2 || page.Entries[0].Msg != "b" || page.Next != -1 {
		t.Fatalf("%+v", page)
	}
}
