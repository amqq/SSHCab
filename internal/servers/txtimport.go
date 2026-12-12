package servers

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ImportRow is one parsed line of a TXT import file.
// Empty fields mean "use the dialog default".
type ImportRow struct {
	Line     int    `json:"line"`
	Host     string `json:"host"`
	Port     int    `json:"port,omitempty"`
	Username string `json:"-"`
	Password string `json:"-"`
	Name     string `json:"name,omitempty"`
}

// RowError is a line that could not be parsed.
type RowError struct {
	Line   int    `json:"line"`
	Text   string `json:"text"`
	Reason string `json:"reason"`
}

// ImportFormatHelp describes the TXT row format; shown in the import dialog.
const ImportFormatHelp = `One server per line: host,port,username,password,name
Only host is required. Empty fields use the defaults from this dialog; an empty name uses the remote hostname.
A private key chosen in this dialog is used for every line, together with the line's password if it has one.
Trailing fields can be omitted. Lines starting with # and blank lines are ignored.
Wrap a field in double quotes if it contains a comma; write a literal double quote as "".`

// ParseImport parses the CSV-style TXT import format:
//
//	host,port,username,password,name
func ParseImport(r io.Reader) ([]ImportRow, []RowError) {
	br := bufio.NewReader(r)
	if b, err := br.Peek(3); err == nil && string(b) == "\uFEFF" {
		_, _ = br.Discard(3) // UTF-8 byte order mark written by some editors
	}
	cr := csv.NewReader(br)
	cr.Comment = '#'
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true

	var (
		rows []ImportRow
		errs []RowError
	)
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				errs = append(errs, RowError{Line: pe.StartLine, Reason: pe.Err.Error()})
				continue
			}
			errs = append(errs, RowError{Reason: err.Error()})
			break
		}
		if len(rec) == 1 && strings.TrimSpace(rec[0]) == "" {
			continue // a line of spaces
		}
		line, _ := cr.FieldPos(0)
		row, reason := parseRecord(rec)
		if reason != "" {
			errs = append(errs, RowError{Line: line, Text: rec[0], Reason: reason})
			continue
		}
		row.Line = line
		rows = append(rows, row)
	}
	return rows, errs
}

func parseRecord(rec []string) (ImportRow, string) {
	if len(rec) > 5 {
		return ImportRow{}, fmt.Sprintf("too many fields (%d); expected host,port,username,password,name", len(rec))
	}
	get := func(i int) string {
		if i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	host, err := NormalizeHost(get(0))
	if err != nil {
		return ImportRow{}, err.Error()
	}
	row := ImportRow{Host: host, Username: get(2), Name: get(4)}
	if i := 3; i < len(rec) {
		row.Password = rec[i] // not trimmed: trailing spaces are kept (leading ones are dropped by the CSV reader)
	}
	if p := get(1); p != "" {
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return ImportRow{}, fmt.Sprintf("invalid port %q", p)
		}
		row.Port = port
	}
	return row, ""
}
