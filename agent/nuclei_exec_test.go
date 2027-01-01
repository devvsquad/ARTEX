package agent

import (
	"encoding/json"
	"testing"
)

func TestBuildNucleiArgv(t *testing.T) {
	tests := []struct {
		name     string
		in       nucleiExecInput
		wantArgv []string
	}{
		{
			name: "minimal - only target",
			in: nucleiExecInput{
				Target: "http://example.com",
			},
			wantArgv: []string{"nuclei", "-jsonl", "-silent", "-nc", "-target", "http://example.com", "-timeout", "15"},
		},
		{
			name: "with cve_id",
			in: nucleiExecInput{
				Target: "http://example.com",
				CVEID:  "CVE-2024-1234",
			},
			wantArgv: []string{"nuclei", "-jsonl", "-silent", "-nc", "-target", "http://example.com", "-id", "CVE-2024-1234", "-timeout", "15"},
		},
		{
			name: "with templates",
			in: nucleiExecInput{
				Target:    "http://example.com",
				Templates: "nuclei/2024/cve-2024-1234.yaml",
			},
			wantArgv: []string{"nuclei", "-jsonl", "-silent", "-nc", "-target", "http://example.com", "-t", "nuclei/2024/cve-2024-1234.yaml", "-timeout", "15"},
		},
		{
			name: "with tags",
			in: nucleiExecInput{
				Target: "http://example.com",
				Tags:   "cve,rce",
			},
			wantArgv: []string{"nuclei", "-jsonl", "-silent", "-nc", "-target", "http://example.com", "-tags", "cve,rce", "-timeout", "15"},
		},
		{
			name: "with severity",
			in: nucleiExecInput{
				Target:  "http://example.com",
				Severity: "critical,high",
			},
			wantArgv: []string{"nuclei", "-jsonl", "-silent", "-nc", "-target", "http://example.com", "-severity", "critical,high", "-timeout", "15"},
		},
		{
			name: "full input",
			in: nucleiExecInput{
				Target:     "http://example.com",
				CVEID:      "CVE-2024-1234",
				Tags:       "cve,rce",
				Severity:   "critical,high",
				Templates:  "",
			},
			wantArgv: []string{"nuclei", "-jsonl", "-silent", "-nc", "-target", "http://example.com", "-id", "CVE-2024-1234", "-tags", "cve,rce", "-severity", "critical,high", "-timeout", "15"},
		},
		{
			name: "cve_id lowercase passed through",
			in: nucleiExecInput{
				Target: "http://example.com",
				CVEID:  "cve-2024-1234",
			},
			wantArgv: []string{"nuclei", "-jsonl", "-silent", "-nc", "-target", "http://example.com", "-id", "cve-2024-1234", "-timeout", "15"},
		},
		{
			name: "severity mixed case passed through",
			in: nucleiExecInput{
				Target:  "http://example.com",
				Severity: "Critical,HIGH,medium",
			},
			wantArgv: []string{"nuclei", "-jsonl", "-silent", "-nc", "-target", "http://example.com", "-severity", "Critical,HIGH,medium", "-timeout", "15"},
		},
		{
			name: "templates relative path accepted",
			in: nucleiExecInput{
				Target:    "http://example.com",
				Templates: "nuclei/2024/cve-2024-1234.yaml",
			},
			wantArgv: []string{"nuclei", "-jsonl", "-silent", "-nc", "-target", "http://example.com", "-t", "nuclei/2024/cve-2024-1234.yaml", "-timeout", "15"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotArgv, err := buildNucleiArgv(tt.in)
			if err != nil {
				t.Errorf("buildNucleiArgv() unexpected error: %v", err)
				return
			}
			if len(gotArgv) != len(tt.wantArgv) {
				t.Errorf("buildNucleiArgv() length mismatch: got %v, want %v", gotArgv, tt.wantArgv)
				return
			}
			for i := range gotArgv {
				if gotArgv[i] != tt.wantArgv[i] {
					t.Errorf("buildNucleiArgv()[%d] = %q, want %q", i, gotArgv[i], tt.wantArgv[i])
				}
			}
		})
	}
}

func TestParseNucleiJSONL(t *testing.T) {
	// Fixture: 3 valid lines + 2 garbage lines + 1 missing-fields line
	fixture := `{"template-id":"CVE-2024-1234","info":{"name":"Test CVE","severity":"critical","tags":["cve","rce"]},"matched-at":"http://example.com/vuln","extracted-results":["evidence1","evidence2"],"type":"http","curl-command":"curl -X GET http://example.com/vuln","host":"example.com"}
garbage line that is not json
{"template-id":"CVE-2024-5678","info":{"name":"Another CVE","severity":"high"},"matched-at":"http://example.com/vuln2","extracted-results":[],"type":"http"}
more garbage
{"template-id":"CVE-2024-9999","info":{},"matched-at":"http://example.com/vuln3"}
{"template-id":"CVE-2024-1111","info":{"name":"Long name that should be truncated because it exceeds the maximum character limit allowed for the name field in the output which is set to two hundred characters and this name is definitely longer than that so it should get cut off at exactly two hundred characters no more no less","severity":"medium"},"matched-at":"http://example.com/vuln4","extracted-results":["short","this is a very long extracted result that should also be truncated at two hundred characters because the limit applies to each extracted entry individually and we want to make sure that works correctly"],"type":"http","curl-command":"curl command that is also very long and should be truncated at the same two hundred character limit because the curl command field also has the same cap applied to it"}`

	results := parseNucleiJSONL(fixture, 100)

	// Should parse 4 valid JSON objects (3 with template-id + 1 with missing fields but has template-id)
	if len(results) != 4 {
		t.Fatalf("expected 4 parsed results, got %d", len(results))
	}

	// Check first result
	if results[0].TemplateID != "CVE-2024-1234" {
		t.Errorf("result[0].TemplateID = %q, want CVE-2024-1234", results[0].TemplateID)
	}
	if results[0].Name != "Test CVE" {
		t.Errorf("result[0].Name = %q, want Test CVE", results[0].Name)
	}
	if results[0].Severity != "critical" {
		t.Errorf("result[0].Severity = %q, want critical", results[0].Severity)
	}
	if results[0].MatchedAt != "http://example.com/vuln" {
		t.Errorf("result[0].MatchedAt = %q, want http://example.com/vuln", results[0].MatchedAt)
	}
	if len(results[0].Extracted) != 2 || results[0].Extracted[0] != "evidence1" || results[0].Extracted[1] != "evidence2" {
		t.Errorf("result[0].Extracted = %v, want [evidence1 evidence2]", results[0].Extracted)
	}
	if results[0].CurlCommand != "curl -X GET http://example.com/vuln" {
		t.Errorf("result[0].CurlCommand = %q, want curl -X GET http://example.com/vuln", results[0].CurlCommand)
	}
	if results[0].Type != "http" {
		t.Errorf("result[0].Type = %q, want http", results[0].Type)
	}

	// Check second result (missing extracted-results, curl-command)
	if results[1].TemplateID != "CVE-2024-5678" {
		t.Errorf("result[1].TemplateID = %q, want CVE-2024-5678", results[1].TemplateID)
	}
	if results[1].CurlCommand != "" {
		t.Errorf("result[1].CurlCommand should be empty, got %q", results[1].CurlCommand)
	}

	// Check third result (missing info fields)
	if results[2].TemplateID != "CVE-2024-9999" {
		t.Errorf("result[2].TemplateID = %q, want CVE-2024-9999", results[2].TemplateID)
	}
	if results[2].Name != "" {
		t.Errorf("result[2].Name should be empty, got %q", results[2].Name)
	}
	if results[2].Severity != "" {
		t.Errorf("result[2].Severity should be empty, got %q", results[2].Severity)
	}

	// Check fourth result (truncation)
	if len(results[3].Name) > nucleiResultFieldMaxChars {
		t.Errorf("result[3].Name length %d exceeds max %d", len(results[3].Name), nucleiResultFieldMaxChars)
	}
	if len(results[3].Extracted) > 1 && len(results[3].Extracted[1]) > nucleiResultFieldMaxChars {
		t.Errorf("result[3].Extracted[1] length %d exceeds max %d", len(results[3].Extracted[1]), nucleiResultFieldMaxChars)
	}
	if len(results[3].CurlCommand) > nucleiResultFieldMaxChars {
		t.Errorf("result[3].CurlCommand length %d exceeds max %d", len(results[3].CurlCommand), nucleiResultFieldMaxChars)
	}

	// Test max_results truncation
	resultsLimited := parseNucleiJSONL(fixture, 2)
	if len(resultsLimited) != 2 {
		t.Errorf("parseNucleiJSONL with max=2 returned %d results, want 2", len(resultsLimited))
	}
}

func TestValidateNucleiExecInput(t *testing.T) {
	tests := []struct {
		name    string
		in      nucleiExecInput
		wantErr bool
	}{
		{
			name: "valid minimal",
			in: nucleiExecInput{
				Target: "http://example.com",
			},
			wantErr: false,
		},
		{
			name: "target missing",
			in: nucleiExecInput{},
			wantErr: true,
		},
		{
			name: "target not absolute URL",
			in: nucleiExecInput{
				Target: "example.com",
			},
			wantErr: true,
		},
		{
			name: "target wrong scheme",
			in: nucleiExecInput{
				Target: "ftp://example.com",
			},
			wantErr: true,
		},
		{
			name: "cve_id and templates both set",
			in: nucleiExecInput{
				Target:     "http://example.com",
				CVEID:      "CVE-2024-1234",
				Templates:  "nuclei/test.yaml",
			},
			wantErr: true,
		},
		{
			name: "cve_id invalid pattern",
			in: nucleiExecInput{
				Target: "http://example.com",
				CVEID:  "CVE-123",
			},
			wantErr: true,
		},
		{
			name: "templates absolute path",
			in: nucleiExecInput{
				Target:    "http://example.com",
				Templates: "/etc/passwd",
			},
			wantErr: true,
		},
		{
			name: "templates with ..",
			in: nucleiExecInput{
				Target:    "http://example.com",
				Templates: "../etc/passwd",
			},
			wantErr: true,
		},
		{
			name: "severity invalid value",
			in: nucleiExecInput{
				Target:  "http://example.com",
				Severity: "critical,invalid",
			},
			wantErr: true,
		},
		{
			name: "valid with all optional fields",
			in: nucleiExecInput{
				Target:     "http://example.com",
				CVEID:      "CVE-2024-1234",
				Tags:       "cve,rce",
				Severity:   "critical,high",
				MaxResults: 50,
				TimeoutMS:  600000,
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := tt.in // copy
			err := validateNucleiExecInput(&in)
			if tt.wantErr {
				if err == nil {
					t.Errorf("validateNucleiExecInput() expected error, got nil")
				}
			} else {
				if err != nil {
					t.Errorf("validateNucleiExecInput() unexpected error: %v", err)
				}
			}
		})
	}
}

func TestNucleiExecOutputJSON(t *testing.T) {
	// Test that the output structure serializes correctly
	out := nucleiExecOutput{
		Matched:   5,
		Shown:     3,
		Truncated: true,
		Results: []nucleiExecResult{
			{
				TemplateID:  "CVE-2024-1234",
				Name:        "Test",
				Severity:    "critical",
				MatchedAt:   "http://example.com",
				Extracted:   []string{"evidence"},
				CurlCommand: "curl ...",
				Type:        "http",
			},
		},
		StderrTail: "some error output",
	}

	data, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var parsed nucleiExecOutput
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	if parsed.Matched != 5 || parsed.Shown != 3 || !parsed.Truncated || len(parsed.Results) != 1 || parsed.StderrTail != "some error output" {
		t.Errorf("round-trip failed: %+v", parsed)
	}
}
