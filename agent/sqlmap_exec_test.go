package agent

import (
	"slices"
	"strings"
	"testing"
)

func TestBuildSQLMapArgv(t *testing.T) {
	tests := []struct {
		name string
		in   sqlmapExecInput
		want []string
	}{
		{
			name: "minimal GET",
			in: sqlmapExecInput{
				URL: "http://example.com/?id=1",
			},
			want: []string{
				"sqlmap", "--batch", "--output-dir=/tmp/sqlmap-artex",
				"-u", "http://example.com/?id=1",
				"-v", "0",
			},
		},
		{
			name: "full input with all options",
			in: sqlmapExecInput{
				URL:            "http://example.com/search",
				Method:         "POST",
				Data:           "q=test&cat=1",
				Param:          "cat",
				Cookie:         "session=abc123",
				Technique:      "BEU",
				Dump:           true,
				Level:          3,
				Risk:           2,
				Tamper:         "space2comment",
				AllowMutations: true,
			},
			want: []string{
				"sqlmap", "--batch", "--output-dir=/tmp/sqlmap-artex",
				"-u", "http://example.com/search",
				"--method", "POST",
				"-p", "cat",
				"--data", "q=test&cat=1",
				"--cookie", "session=abc123",
				"--technique", "BEU",
				"--level", "3",
				"--risk", "2",
				"--tamper", "space2comment",
				"--dump",
				"-v", "0",
			},
		},
		{
			name: "GET with param and technique",
			in: sqlmapExecInput{
				URL:       "http://example.com/?id=1&foo=bar",
				Param:     "id",
				Technique: "T",
			},
			want: []string{
				"sqlmap", "--batch", "--output-dir=/tmp/sqlmap-artex",
				"-u", "http://example.com/?id=1&foo=bar",
				"-p", "id",
				"--technique", "T",
				"-v", "0",
			},
		},
		{
			name: "PUT method with allow_mutations",
			in: sqlmapExecInput{
				URL:            "http://example.com/api/item",
				Method:         "PUT",
				Data:           `{"id":1}`,
				AllowMutations: true,
			},
			want: []string{
				"sqlmap", "--batch", "--output-dir=/tmp/sqlmap-artex",
				"-u", "http://example.com/api/item",
				"--method", "PUT",
				"--data", `{"id":1}`,
				"-v", "0",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildSQLMapArgv(tc.in)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("buildSQLMapArgv = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestValidateSQLMapInput(t *testing.T) {
	tests := []struct {
		name    string
		in      sqlmapExecInput
		wantErr string
	}{
		{
			name: "valid minimal",
			in: sqlmapExecInput{
				URL: "http://example.com/?id=1",
			},
			wantErr: "",
		},
		{
			name: "valid with all fields",
			in: sqlmapExecInput{
				URL:            "https://example.com/search",
				Method:         "POST",
				Data:           "q=test",
				Param:          "q",
				Cookie:         "a=b",
				Technique:      "BEUSTQ",
				Dump:           true,
				Level:          5,
				Risk:           3,
				Tamper:         "space2comment",
				AllowMutations: true,
			},
			wantErr: "",
		},
		{
			name: "invalid URL scheme",
			in: sqlmapExecInput{
				URL: "ftp://example.com/",
			},
			wantErr: "url scheme must be http or https",
		},
		{
			name: "invalid URL missing host",
			in: sqlmapExecInput{
				URL: "http://",
			},
			wantErr: "url host is required",
		},
		{
			name: "invalid URL parse",
			in: sqlmapExecInput{
				URL: "not a url",
			},
			wantErr: "url scheme must be http or https",
		},
		{
			name: "cookie too long",
			in: sqlmapExecInput{
				URL:    "http://example.com/",
				Cookie: strings.Repeat("a", 2049),
			},
			wantErr: "cookie exceeds 2KB limit",
		},
		{
			name: "data too long",
			in: sqlmapExecInput{
				URL:  "http://example.com/",
				Data: strings.Repeat("a", 8193),
			},
			wantErr: "data exceeds 8KB limit",
		},
		{
			name: "param too long",
			in: sqlmapExecInput{
				URL:   "http://example.com/",
				Param: strings.Repeat("a", 201),
			},
			wantErr: "param exceeds 200 character limit",
		},
		{
			name: "technique too long",
			in: sqlmapExecInput{
				URL:       "http://example.com/",
				Technique: strings.Repeat("B", 11),
			},
			wantErr: "technique exceeds 10 character limit",
		},
		{
			name: "technique invalid character",
			in: sqlmapExecInput{
				URL:       "http://example.com/",
				Technique: "BEX", // X is invalid
			},
			wantErr: "technique contains invalid character",
		},
		{
			name: "tamper too long",
			in: sqlmapExecInput{
				URL:    "http://example.com/",
				Tamper: strings.Repeat("a", 65),
			},
			wantErr: "tamper exceeds 64 character limit",
		},
		{
			name: "level too high",
			in: sqlmapExecInput{
				URL:   "http://example.com/",
				Level: 6,
			},
			wantErr: "level must be 1-5",
		},
		{
			name: "level negative",
			in: sqlmapExecInput{
				URL:   "http://example.com/",
				Level: -1,
			},
			wantErr: "level must be 1-5",
		},
		{
			name: "risk too high",
			in: sqlmapExecInput{
				URL:  "http://example.com/",
				Risk: 4,
			},
			wantErr: "risk must be 1-3",
		},
		{
			name: "risk negative",
			in: sqlmapExecInput{
				URL:  "http://example.com/",
				Risk: -1,
			},
			wantErr: "risk must be 1-3",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSQLMapInput(tc.in)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("want error %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestCheckMutationGate(t *testing.T) {
	tests := []struct {
		name    string
		in      sqlmapExecInput
		wantErr string
	}{
		{
			name: "GET without dump - no mutation needed",
			in: sqlmapExecInput{
				URL:    "http://example.com/?id=1",
				Method: "GET",
				Dump:   false,
			},
			wantErr: "",
		},
		{
			name: "GET with dump - mutation needed",
			in: sqlmapExecInput{
				URL:    "http://example.com/?id=1",
				Method: "GET",
				Dump:   true,
			},
			wantErr: "this request changes the target: set allow_mutations=true",
		},
		{
			name: "GET with dump and allow_mutations - OK",
			in: sqlmapExecInput{
				URL:            "http://example.com/?id=1",
				Method:         "GET",
				Dump:           true,
				AllowMutations: true,
			},
			wantErr: "",
		},
		{
			name: "POST without allow_mutations - mutation needed",
			in: sqlmapExecInput{
				URL:    "http://example.com/search",
				Method: "POST",
				Data:   "q=test",
			},
			wantErr: "this request changes the target: set allow_mutations=true",
		},
		{
			name: "POST with allow_mutations - OK",
			in: sqlmapExecInput{
				URL:            "http://example.com/search",
				Method:         "POST",
				Data:           "q=test",
				AllowMutations: true,
			},
			wantErr: "",
		},
		{
			name: "PUT without allow_mutations - mutation needed",
			in: sqlmapExecInput{
				URL:    "http://example.com/api/item",
				Method: "PUT",
			},
			wantErr: "this request changes the target: set allow_mutations=true",
		},
		{
			name: "PATCH without allow_mutations - mutation needed",
			in: sqlmapExecInput{
				URL:    "http://example.com/api/item",
				Method: "PATCH",
			},
			wantErr: "this request changes the target: set allow_mutations=true",
		},
		{
			name: "DELETE without allow_mutations - mutation needed",
			in: sqlmapExecInput{
				URL:    "http://example.com/api/item",
				Method: "DELETE",
			},
			wantErr: "this request changes the target: set allow_mutations=true",
		},
		{
			name: "method case insensitive - post",
			in: sqlmapExecInput{
				URL:    "http://example.com/",
				Method: "post",
			},
			wantErr: "this request changes the target: set allow_mutations=true",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := checkMutationGate(tc.in)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("want error %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestParseSQLMapOutput(t *testing.T) {
	tests := []struct {
		name               string
		stdout             string
		stderr             string
		cookie             string
		wantInjection      bool
		wantDBs            []string
		wantTailContains   string
		wantTailNotContain string
	}{
		{
			name:          "injection detected - might be injectable",
			stdout:        "[12:34:56] [INFO] testing connection to the target URL\n[12:34:57] [INFO] heuristic test shows that GET parameter 'id' might be injectable\n[12:34:58] [INFO] the back-end DBMS is MySQL",
			wantInjection: true,
			wantDBs:       []string{},
		},
		{
			name:          "injection detected - is injectable",
			stdout:        "Parameter: id (GET)\n    Type: boolean-based blind\n    Title: AND boolean-based blind - WHERE or HAVING clause\n    Payload: id=1 AND 1=1\n---\n[12:34:59] [INFO] GET parameter 'id' is injectable",
			wantInjection: true,
			wantDBs:       []string{},
		},
		{
			name:          "not injectable",
			stdout:        "[12:34:56] [INFO] testing connection to the target URL\n[12:34:57] [INFO] GET parameter 'id' is not injectable",
			wantInjection: false,
			wantDBs:       []string{},
		},
		{
			name:               "cookie redaction",
			stdout:             "Cookie: session=secret123\n[12:34:56] [INFO] testing with cookie",
			cookie:             "session=secret123",
			wantTailNotContain: "secret123",
			wantTailContains:   "<redacted>",
			wantDBs:            []string{},
		},
		{
			name:    "database names detected",
			stdout:  "available databases [3]:\n[*] information_schema\n[*] mysql\n[*] testdb\n",
			wantDBs: []string{"information_schema", "mysql", "testdb"},
		},
		{
			name:          "table and count markers",
			stdout:        "Database: testdb\nTable: users\n[12:34:56] [INFO] fetched data: count(*) = 42",
			wantInjection: true,
			wantDBs:       []string{},
		},
		{
			name:             "output tail capped at 8KB",
			stdout:           strings.Repeat("x", 10000),
			wantTailContains: strings.Repeat("x", 8192), // will be capped at 8KB
			wantDBs:          []string{},
		},
		{
			name:    "empty output",
			stdout:  "",
			wantDBs: []string{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := parseSQLMapOutput(tc.stdout, tc.stderr, tc.cookie)
			if result.injectionDetected != tc.wantInjection {
				t.Fatalf("injectionDetected = %v, want %v", result.injectionDetected, tc.wantInjection)
			}
			if !slices.Equal(result.dbsDetected, tc.wantDBs) {
				t.Fatalf("dbsDetected = %v, want %v", result.dbsDetected, tc.wantDBs)
			}
			if tc.wantTailContains != "" && !strings.Contains(result.outputTail, tc.wantTailContains) {
				t.Fatalf("outputTail %q does not contain %q", result.outputTail, tc.wantTailContains)
			}
			if tc.wantTailNotContain != "" && strings.Contains(result.outputTail, tc.wantTailNotContain) {
				t.Fatalf("outputTail %q must not contain %q", result.outputTail, tc.wantTailNotContain)
			}
			if len(result.outputTail) > sqlmapOutputTailCap {
				t.Fatalf("outputTail is %d bytes, cap is %d", len(result.outputTail), sqlmapOutputTailCap)
			}
		})
	}
}

func TestBuildSQLMapArgvNoShellFlags(t *testing.T) {
	// Verify that dangerous flags are never included
	in := sqlmapExecInput{
		URL:            "http://example.com/?id=1",
		Dump:           true,
		AllowMutations: true,
	}
	argv := buildSQLMapArgv(in)

	dangerousFlags := []string{"--os-shell", "--os-pwn", "--priv-esc", "--file-write", "--sql-shell"}
	for _, flag := range dangerousFlags {
		if slices.Contains(argv, flag) {
			t.Errorf("argv must not contain dangerous flag %s: %v", flag, argv)
		}
	}
}

func TestBuildSQLMapArgvDefaults(t *testing.T) {
	in := sqlmapExecInput{
		URL: "http://example.com/?id=1",
	}
	argv := buildSQLMapArgv(in)

	for _, want := range []string{"--batch", "--output-dir=/tmp/sqlmap-artex", "-v", "0"} {
		if !slices.Contains(argv, want) {
			t.Errorf("argv missing default %q: %v", want, argv)
		}
	}

	// Default method GET should not add --method
	for i, arg := range argv {
		if arg == "--method" {
			t.Fatalf("unexpected --method flag at index %d: %v", i, argv)
		}
	}
}
