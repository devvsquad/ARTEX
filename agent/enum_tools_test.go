package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/wire"
)

func TestReadOracleValidate(t *testing.T) {
	cases := []struct {
		name string
		in   readOracleInput
		want string
	}{
		{"no transport", readOracleInput{}, "transport must be"},
		{"http no url", readOracleInput{Transport: "http"}, "absolute http/https"},
		{"http no path placeholder", readOracleInput{Transport: "http", URL: "http://x/read"}, "must reference {PATH}"},
		{"command no placeholder", readOracleInput{Transport: "command", CommandTemplate: "cat /etc/passwd"}, "must contain {PATH}"},
		{"read without read_path", readOracleInput{Transport: "http", URL: "http://x/{PATH}", Mode: "read"}, "read mode requires read_path"},
		{"bad max_probes", readOracleInput{Transport: "http", URL: "http://x/{PATH}", MaxProbes: 26}, "max_probes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.in.validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
		})
	}
	// Valid http + valid command pass.
	if err := (readOracleInput{Transport: "http", URL: "http://x/{PATH}"}).validate(); err != nil {
		t.Fatalf("valid http refused: %v", err)
	}
	if err := (readOracleInput{Transport: "command", CommandTemplate: "cat {PATH}"}).validate(); err != nil {
		t.Fatalf("valid command refused: %v", err)
	}
}

func TestReadOracleDefaultPaths(t *testing.T) {
	linux := readOracleDefaultPaths("linux")
	win := readOracleDefaultPaths("windows")
	if !slicesContains(linux, "/etc/passwd") {
		t.Fatal("linux list missing /etc/passwd")
	}
	if len(win) == 0 || !strings.Contains(win[0], "Windows") {
		t.Fatalf("windows list wrong: %v", win)
	}
	if len(linux) > readOracleMaxProbes {
		t.Fatalf("linux default list longer than the cap")
	}
}

func TestReadOracleClassify(t *testing.T) {
	p := readOracleClassify("/etc/passwd", "root:x:0:0:", nil, false)
	if p.Class != "content" || p.Bytes == 0 {
		t.Fatalf("content misclassified: %+v", p)
	}
	p2 := readOracleClassify("/missing", "", nil, false)
	if p2.Class != "empty" {
		t.Fatalf("empty misclassified: %+v", p2)
	}
	p3 := readOracleClassify("/x", "", errorsNew("permission denied"), false)
	if p3.Class != "error" || !strings.Contains(p3.Note, "permission") {
		t.Fatalf("error misclassified: %+v", p3)
	}
	// Full mode returns full content; scan mode caps the snippet.
	long := strings.Repeat("A", 1000)
	p4 := readOracleClassify("/long", long, nil, false)
	if len(p4.Content) > readOracleSnippetCap {
		t.Fatalf("scan snippet not capped: %d", len(p4.Content))
	}
	p5 := readOracleClassify("/long", long, nil, true)
	if len(p5.Content) != 1000 {
		t.Fatalf("read mode should return full content: %d", len(p5.Content))
	}
}

func TestReadOracleToolScanHTTP(t *testing.T) {
	// Outside a task the http transport fails closed (probes must be recorded
	// through the traffic recorder) — assert that, plus the URL substitution.
	tool := NewToolSet(nil, "worker").readOracle()
	res, err := tool.Call(t.Context(), json.RawMessage(`{"transport":"http","url":"http://127.0.0.1:1/read?f={PATH}","mode":"scan"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Flatten(), "traffic recording") {
		t.Fatalf("http transport should require the recorder: %q", clipErr(res.Flatten()))
	}
	// Request-building substitution is pure logic: verify all three surfaces.
	in := readOracleInput{
		Transport: "http", URL: "http://x/read?f={PATH}",
		Headers: []wire.Header{{Name: "X-File", Value: "{PATH}"}},
	}
	reqs, err := readOracleHTTPRequests(in, []string{"/etc/passwd"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reqs[0].URL, "f=/etc/passwd") {
		t.Fatalf("url substitution missing: %s", reqs[0].URL)
	}
	if len(reqs[0].Headers) != 1 || reqs[0].Headers[0].Value != "/etc/passwd" {
		t.Fatalf("header substitution missing: %+v", reqs[0].Headers)
	}
}

func TestReadOracleToolCommandGate(t *testing.T) {
	tool := NewToolSet(nil, "worker").readOracle()
	// No sandbox context: the command transport must fail closed.
	res, err := tool.Call(t.Context(), json.RawMessage(`{"transport":"command","command_template":"cat {PATH}"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Flatten(), "sandbox") && !strings.Contains(res.Flatten(), "error") {
		t.Fatalf("command transport without sandbox should fail closed: %q", res.Flatten()[:200])
	}
}

func TestLLMProbeValidate(t *testing.T) {
	if err := (llmProbeInput{URL: "not-a-url"}).validate(); err == nil {
		t.Fatal("invalid URL should error")
	}
	if err := (llmProbeInput{URL: "http://x/ask"}).validate(); err != nil {
		t.Fatalf("valid input refused: %v", err)
	}
	in := llmProbeInput{URL: "http://x/ask", BodyTemplate: `{"q":"{PROMPT}"}`}
	if err := in.validate(); err != nil {
		t.Fatalf("custom template refused: %v", err)
	}
	if err := (llmProbeInput{URL: "http://x/ask", Suites: []string{"nope"}}).validate(); err == nil {
		t.Fatal("unknown suite should error")
	}
}

func TestLLMProbeFingerprintSuite(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Msg string `json:"msg"` }
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = append(got, body.Msg)
		_, _ = w.Write([]byte(`{"reply":"canned refusal","sql":null,"result":null}`))
	}))
	defer srv.Close()

	tool := NewToolSet(nil, "worker").llmProbe()
	ctx := wireTestContext("7", []string{"127.0.0.1/32"}, &fakeWireRecorder{})
	res, err := tool.Call(ctx, json.RawMessage(`{"url":"`+srv.URL+`/ask"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := res.Flatten()
	if !strings.Contains(text, "field=llm_probe") {
		t.Fatalf("missing envelope: %q", clipErr(text))
	}
	if !strings.Contains(text, `"requests_sent":`) {
		t.Fatalf("missing summary: %q", clipErr(text))
	}
	if len(got) < 10 {
		t.Fatalf("expected the full default suite (~13 probes), got %d; response: %s", len(got), text)
	}
}

func slicesContains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func clipErr(s string) string {
	if len(s) > 300 {
		return s[:300]
	}
	return s
}

func errorsNew(s string) error { return &stringError{s} }

type stringError struct{ s string }

func (e *stringError) Error() string { return e.s }
