package servers

import (
	"strings"
	"testing"
)

func TestParseImport(t *testing.T) {
	in := `# host,port,username,password,name
10.0.0.5
10.0.0.6,2222

10.0.0.7,,deploy,,web-3
10.0.0.8,22,root,"pa,ss""word",db-1
[2001:db8::1],22
bad host,22
10.0.0.9,99999
10.0.0.10,22,u,p,n,extra
WEB.example.com
10.0.0.11:22
`
	rows, errs := ParseImport(strings.NewReader(in))

	wantRows := []ImportRow{
		{Line: 2, Host: "10.0.0.5"},
		{Line: 3, Host: "10.0.0.6", Port: 2222},
		{Line: 5, Host: "10.0.0.7", Username: "deploy", Name: "web-3"},
		{Line: 6, Host: "10.0.0.8", Port: 22, Username: "root", Password: `pa,ss"word`, Name: "db-1"},
		{Line: 7, Host: "2001:db8::1", Port: 22},
		{Line: 11, Host: "web.example.com"},
	}
	if len(rows) != len(wantRows) {
		t.Fatalf("got %d rows: %+v", len(rows), rows)
	}
	for i, w := range wantRows {
		if rows[i] != w {
			t.Errorf("row %d = %+v, want %+v", i, rows[i], w)
		}
	}

	wantErrLines := []int{8, 9, 10, 12}
	if len(errs) != len(wantErrLines) {
		t.Fatalf("got %d errors: %+v", len(errs), errs)
	}
	for i, l := range wantErrLines {
		if errs[i].Line != l {
			t.Errorf("error %d on line %d, want %d (%s)", i, errs[i].Line, l, errs[i].Reason)
		}
	}
}

func TestParseImportBadQuoteContinues(t *testing.T) {
	rows, errs := ParseImport(strings.NewReader("10.0.0.1,22,root,\"unterminated\n10.0.0.2\n"))
	// An unterminated quote swallows the rest of the file in CSV; it must be
	// reported, not silently ignored.
	if len(errs) == 0 {
		t.Fatalf("expected an error, rows=%+v", rows)
	}
}
