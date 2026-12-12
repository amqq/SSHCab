// Package logview reads SSHCab's JSON log file for the Logs page, newest
// entries first, without loading the whole file.
package logview

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"
)

const (
	chunkSize    = 64 << 10
	maxLineLen   = 64 << 10 // longer lines are cut
	maxScanBytes = 16 << 20 // bytes scanned per request when filtering
)

// Entry is one log line.
type Entry struct {
	Offset int64          `json:"offset"` // byte offset of the line, a stable id
	Time   *time.Time     `json:"time,omitempty"`
	Level  string         `json:"level"` // DEBUG, INFO, WARN, ERROR, or "" for non-JSON lines
	Msg    string         `json:"msg"`
	Attrs  map[string]any `json:"attrs,omitempty"`
}

// Query selects entries.
type Query struct {
	Before   int64  // read lines that start before this offset; <0 = end of file
	Limit    int    // maximum entries returned
	MinLevel string // "", DEBUG, INFO, WARN or ERROR
	Search   string // case-insensitive substring of the raw line
}

// Page is a batch of entries, newest first.
type Page struct {
	Entries []Entry `json:"entries"`
	// Next is the Before value for the next (older) page; -1 when the start
	// of the file was reached.
	Next int64 `json:"next"`
	Size int64 `json:"size"` // file size when read
}

var levelRank = map[string]int{"DEBUG": 0, "INFO": 1, "WARN": 2, "ERROR": 3}

// ErrNoFile is returned when the log file does not exist yet.
var ErrNoFile = errors.New("the log file does not exist yet")

// Read returns entries matching q from the file at path.
func Read(path string, q Query) (Page, error) {
	f, err := os.Open(path) //nolint:gosec // logging.output from config.yaml
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Page{Entries: []Entry{}, Next: -1}, ErrNoFile
		}
		return Page{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Page{}, err
	}
	size := st.Size()
	pos := q.Before
	if pos < 0 || pos > size {
		pos = size
	}
	if q.Limit <= 0 {
		q.Limit = 500
	}
	minRank := levelRank[strings.ToUpper(q.MinLevel)]
	search := strings.ToLower(strings.TrimSpace(q.Search))

	page := Page{Entries: []Entry{}, Size: size, Next: -1}
	var (
		rest    []byte // bytes from the start of the current chunk up to the next line start
		scanned int64
	)
	buf := make([]byte, chunkSize)
	for pos > 0 || len(rest) > 0 {
		if pos > 0 {
			n := int64(chunkSize)
			if pos < n {
				n = pos
			}
			pos -= n
			if _, err := f.ReadAt(buf[:n], pos); err != nil && !errors.Is(err, io.EOF) {
				return page, err
			}
			scanned += n
			rest = append(append([]byte(nil), buf[:n]...), rest...)
		}
		// Process complete lines from the end. A line is complete when it is
		// preceded by '\n' or starts at offset 0.
		for {
			i := bytes.LastIndexByte(trimNL(rest), '\n')
			if i < 0 {
				if pos > 0 && len(rest) < maxLineLen*4 {
					break // need more data for this line
				}
				i = -1 // start of file (or a giant line): take everything
			}
			line := trimNL(rest[i+1:])
			lineOff := pos + int64(i+1)
			rest = rest[:i+1]
			if len(bytes.TrimSpace(line)) > 0 {
				if e, ok := parse(line, lineOff, minRank, search); ok {
					page.Entries = append(page.Entries, e)
					if len(page.Entries) >= q.Limit {
						page.Next = lineOff
						return page, nil
					}
				}
			}
			if i < 0 {
				rest = nil
				break
			}
		}
		if scanned >= maxScanBytes && pos > 0 {
			page.Next = pos + int64(len(rest))
			return page, nil
		}
	}
	return page, nil
}

func trimNL(b []byte) []byte {
	return bytes.TrimRight(b, "\r\n")
}

func parse(line []byte, off int64, minRank int, search string) (Entry, bool) {
	cut := len(line) > maxLineLen
	if cut {
		line = line[:maxLineLen]
	}
	if search != "" && !strings.Contains(strings.ToLower(string(line)), search) {
		return Entry{}, false
	}
	e := Entry{Offset: off}
	var m map[string]any
	if json.Unmarshal(line, &m) != nil {
		if !cut {
			return Entry{}, false // SSHCab only writes JSON lines
		}
		// A very long entry: no longer valid JSON once cut, so it is shown
		// as raw text (without a level, so only when no level filter is set).
		e.Msg = strings.ToValidUTF8(string(line), "") + "…"
		return e, minRank == 0
	}
	if v, ok := m["level"].(string); ok {
		e.Level = strings.ToUpper(v)
	}
	if levelRank[e.Level] < minRank {
		return Entry{}, false
	}
	if v, ok := m["time"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			e.Time = &t
		}
	}
	e.Msg, _ = m["msg"].(string)
	delete(m, "time")
	delete(m, "level")
	delete(m, "msg")
	if len(m) > 0 {
		e.Attrs = m
	}
	return e, true
}
