package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

const sqlmapExecToolName = "sqlmap_exec"

const (
	sqlmapDefaultTimeoutMS = 120000
	sqlmapMaxTimeoutMS     = 600000
	sqlmapBinaryCheckMS    = 5000
	sqlmapOutputTailCap    = 8 * 1024 // 8KB
)

// sqlmapExecInput is the validated input for sqlmap_exec.
type sqlmapExecInput struct {
	URL           string `json:"url"`
	Param         string `json:"param,omitempty"`
	Data          string `json:"data,omitempty"`
	Method        string `json:"method,omitempty"`
	Cookie        string `json:"cookie,omitempty"`
	Technique     string `json:"technique,omitempty"`
	Dump          bool   `json:"dump,omitempty"`
	Level         int    `json:"level,omitempty"`
	Risk          int    `json:"risk,omitempty"`
	Tamper        string `json:"tamper,omitempty"`
	AllowMutations bool   `json:"allow_mutations,omitempty"`
	TimeoutMS     int    `json:"timeout_ms,omitempty"`
}

// sqlmapExecOutput is the structured result returned by sqlmap_exec.
type sqlmapExecOutput struct {
	ExitCode         int      `json:"exit_code"`
	TimedOut         bool     `json:"timed_out"`
	DurationS        float64  `json:"duration_s"`
	InjectionDetected bool    `json:"injection_detected"`
	DBsDetected      []string `json:"dbs_detected,omitempty"`
	OutputTail       string   `json:"output_tail"`
}

// validTechniques is the set of valid sqlmap technique letters (BEUSTQ).
const validTechniques = "BEUSTQ"

// sqlmapExecTool builds the sqlmap_exec tool.
func (t *ToolSet) sqlmapExec() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: sqlmapExecToolName,
		Description: "Run sqlmap inside the task sandbox to exploit a SQL injection already confirmed with verify_sqli. " +
			"Every run is authorized by the task egress policy; the target URL must pass the gate. " +
			"Set allow_mutations=true when dump=true or when method is POST/PUT/PATCH/DELETE (state-changing). " +
			"On deployments without ARTEX_SANDBOX=required the tool refuses and says to use Bash instead — the target gate still applies. " +
			"sqlmap may be missing in this environment (the error says so). Output is bounded to the last 8KB. " +
			"Never requests an OS shell (--os-shell, --os-pwn, --priv-esc, --file-write, --sql-shell are deliberately excluded).",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "absolute http/https URL of the confirmed-injectable endpoint",
				},
				"param": map[string]any{
					"type":        "string",
					"description": "parameter to test; omit to let sqlmap find it (prefer specifying)",
				},
				"data": map[string]any{
					"type":        "string",
					"description": "POST body",
				},
				"method": map[string]any{
					"type":        "string",
					"description": "HTTP method (default GET)",
				},
				"cookie": map[string]any{
					"type":        "string",
					"description": "session cookie for authenticated endpoints",
				},
				"technique": map[string]any{
					"type":        "string",
					"description": "subset of BEUSTQ, default all",
				},
				"dump": map[string]any{
					"type":        "boolean",
					"description": "extract data from the database (needs allow_mutations)",
					"default":     false,
				},
				"level": map[string]any{
					"type":        "integer",
					"description": "sqlmap level 1-5 (default 1)",
					"minimum":     1,
					"maximum":     5,
				},
				"risk": map[string]any{
					"type":        "integer",
					"description": "sqlmap risk 1-3 (default 1)",
					"minimum":     1,
					"maximum":     3,
				},
				"tamper": map[string]any{
					"type":        "string",
					"description": "single tamper script name",
				},
				"allow_mutations": map[string]any{
					"type":        "boolean",
					"description": "required true when dump=true or method is POST/PUT/PATCH/DELETE",
					"default":     false,
				},
				"timeout_ms": map[string]any{
					"type":        "integer",
					"description": "timeout in ms (default 120000, max 600000)",
					"minimum":     1000,
					"maximum":     sqlmapMaxTimeoutMS,
				},
			},
			"required": []string{"url"},
		},
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in sqlmapExecInput
			if err := json.Unmarshal(input, &in); err != nil {
				return actool.Errorf(sqlmapExecToolName + ": invalid input"), nil
			}

			// Bound the timeout
			timeoutMS := in.TimeoutMS
			if timeoutMS <= 0 {
				timeoutMS = sqlmapDefaultTimeoutMS
			}
			if timeoutMS > sqlmapMaxTimeoutMS {
				timeoutMS = sqlmapMaxTimeoutMS
			}

			ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
			defer cancel()
			defer intercept.StartStatefulHeartbeat(ctx)()

			out, err := runSQLMapExec(ctx, in, timeoutMS)
			if err != nil {
				return actool.Errorf(sqlmapExecToolName + ": " + err.Error()), nil
			}

			env := newDataEnvelope()
			b, _ := json.Marshal(out)
			return actool.Text(env.wrap(sqlmapExecToolName, string(b))), nil
		},
	})
}

// runSQLMapExec runs the pre-execution checks, builds argv, executes sqlmap, and parses output.
func runSQLMapExec(ctx context.Context, in sqlmapExecInput, timeoutMS int) (sqlmapExecOutput, error) {
	// 1. Parse URL; must be absolute http/https
	parsedURL, err := url.Parse(strings.TrimSpace(in.URL))
	if err != nil {
		return sqlmapExecOutput{}, errors.New("url must be a valid absolute http/https URL")
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return sqlmapExecOutput{}, errors.New("url scheme must be http or https")
	}
	if parsedURL.Host == "" {
		return sqlmapExecOutput{}, errors.New("url host is required")
	}
	urlStr := parsedURL.String()

	// 2. URL gate: intercept.GateRenderedURL
	if res := intercept.GateRenderedURL(ctx, sqlmapExecToolName, urlStr); res.Code != "" {
		return sqlmapExecOutput{}, errors.New(guardTargetBlockMessage(res))
	}

	// 3. Sandbox egress policy
	pol := SandboxEgressPolicy(ctx)
	if pol == nil {
		return sqlmapExecOutput{}, errors.New("sandbox sqlmap_exec blocked: missing task egress policy")
	}
	if err := pol.CheckURL(ctx, urlStr); err != nil {
		return sqlmapExecOutput{}, fmt.Errorf("sandbox sqlmap_exec blocked: %w", err)
	}

	// 4. Sandbox context check
	if SandboxContextMissing(ctx) {
		return sqlmapExecOutput{}, errors.New("sqlmap_exec cannot run here: this standalone conversation has no sandbox execution context, and ARTEX_SANDBOX=required allows no local fallback")
	}

	// 5. Non-required-sandbox deployments
	if !SandboxRequired() {
		return sqlmapExecOutput{}, errors.New("sqlmap_exec runs inside the task sandbox, which is not enabled on this deployment (ARTEX_SANDBOX is not 'required'). Run sqlmap directly via Bash instead — the target gate still applies.")
	}

	// 6. Input length caps
	if len(in.Cookie) > 2048 {
		return sqlmapExecOutput{}, errors.New("cookie exceeds 2KB limit")
	}
	if len(in.Data) > 8192 {
		return sqlmapExecOutput{}, errors.New("data exceeds 8KB limit")
	}
	if len(in.Param) > 200 {
		return sqlmapExecOutput{}, errors.New("param exceeds 200 character limit")
	}
	if in.Technique != "" {
		if len(in.Technique) > 10 {
			return sqlmapExecOutput{}, errors.New("technique exceeds 10 character limit")
		}
		for _, c := range in.Technique {
			if !strings.Contains(validTechniques, string(c)) {
				return sqlmapExecOutput{}, fmt.Errorf("technique contains invalid character %q; valid: %s", c, validTechniques)
			}
		}
	}
	if len(in.Tamper) > 64 {
		return sqlmapExecOutput{}, errors.New("tamper exceeds 64 character limit")
	}
	if in.Level < 0 || in.Level > 5 {
		return sqlmapExecOutput{}, errors.New("level must be 1-5")
	}
	if in.Risk < 0 || in.Risk > 3 {
		return sqlmapExecOutput{}, errors.New("risk must be 1-3")
	}

	// 7. Mutation gate
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = "GET"
	}
	mutationMethods := map[string]bool{"POST": true, "PUT": true, "PATCH": true, "DELETE": true}
	needsMutations := in.Dump || mutationMethods[method]
	if needsMutations && !in.AllowMutations {
		return sqlmapExecOutput{}, errors.New("this request changes the target: set allow_mutations=true if exploitation is authorized for this task")
	}

	// 8. Binary check
	probeCtx, cancel := context.WithTimeout(ctx, time.Duration(sqlmapBinaryCheckMS)*time.Millisecond)
	defer cancel()
	resp, err := execInSandbox(probeCtx, []string{"sh", "-c", "command -v sqlmap"}, "", sqlmapBinaryCheckMS, nil, false)
	if err != nil {
		return sqlmapExecOutput{}, errors.New("sqlmap is not installed in this task environment. Use verify_sqli to confirm injection and record it as a finding, or report the missing dependency.")
	}
	if resp.TimedOut || resp.ExitCode != 0 || strings.TrimSpace(resp.Stdout) == "" {
		return sqlmapExecOutput{}, errors.New("sqlmap is not installed in this task environment. Use verify_sqli to confirm injection and record it as a finding, or report the missing dependency.")
	}

	// Build argv and execute
	argv := buildSQLMapArgv(in)
	start := time.Now()
	execCtx, execCancel := context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
	defer execCancel()
	resp, err = execInSandbox(execCtx, argv, "", timeoutMS, nil, true)
	duration := time.Since(start).Seconds()

	if err != nil {
		return sqlmapExecOutput{}, fmt.Errorf("sandbox execution failed: %w", err)
	}

	// Parse output
	output := parseSQLMapOutput(resp.Stdout, resp.Stderr, in.Cookie)

	return sqlmapExecOutput{
		ExitCode:          resp.ExitCode,
		TimedOut:          resp.TimedOut,
		DurationS:         duration,
		InjectionDetected: output.injectionDetected,
		DBsDetected:       output.dbsDetected,
		OutputTail:        output.outputTail,
	}, nil
}

// buildSQLMapArgv constructs the argv for sqlmap. Pure function for testability.
// Deliberate restriction: never includes --os-shell, --os-pwn, --priv-esc, --file-write, --sql-shell.
func buildSQLMapArgv(in sqlmapExecInput) []string {
	argv := []string{"sqlmap", "--batch", "--output-dir=/tmp/sqlmap-artex", "-u", in.URL}

	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = "GET"
	}
	if method != "GET" {
		argv = append(argv, "--method", method)
	}

	if in.Param != "" {
		argv = append(argv, "-p", in.Param)
	}

	if in.Data != "" {
		argv = append(argv, "--data", in.Data)
	}

	if in.Cookie != "" {
		argv = append(argv, "--cookie", in.Cookie)
	}

	if in.Technique != "" {
		argv = append(argv, "--technique", in.Technique)
	}

	if in.Level > 1 {
		argv = append(argv, "--level", strconv.Itoa(in.Level))
	}

	if in.Risk > 1 {
		argv = append(argv, "--risk", strconv.Itoa(in.Risk))
	}

	if in.Tamper != "" {
		argv = append(argv, "--tamper", in.Tamper)
	}

	if in.Dump {
		argv = append(argv, "--dump")
	}

	argv = append(argv, "-v", "0")

	return argv
}

// sqlmapParseResult holds the parsed output from sqlmap stdout/stderr.
type sqlmapParseResult struct {
	injectionDetected bool
	dbsDetected       []string
	outputTail        string
}

// parseSQLMapOutput parses sqlmap stdout/stderr for markers and caps the tail to 8KB.
// Redacts cookie value from any echoed output.
func parseSQLMapOutput(stdout, stderr, cookie string) sqlmapParseResult {
	combined := stdout
	if stderr != "" {
		if combined != "" {
			combined += "\n"
		}
		combined += stderr
	}

	// Redact cookie from output
	if cookie != "" {
		combined = strings.ReplaceAll(combined, cookie, "<redacted>")
	}

	// Check for injection markers
	injectionDetected := false
	dbsDetected := []string{}

	lines := strings.Split(combined, "\n")
	for _, line := range lines {
		lower := strings.ToLower(line)
		// sqlmap markers for injectability
		if strings.Contains(lower, "might be injectable") ||
			strings.Contains(lower, "is injectable") ||
			strings.Contains(lower, "appears to be injectable") {
			injectionDetected = true
		}
		// Backend DBMS detection
		if strings.Contains(lower, "back-end dbms:") {
			// Could extract DBMS name here if needed
		}
		// Available databases
		if strings.Contains(lower, "available databases") ||
			strings.Contains(lower, "database:") {
			// Try to extract database names from subsequent lines
			// Simple heuristic: look for lines that look like database names
		}
		// Table and count markers
		if strings.Contains(lower, "table:") || strings.Contains(lower, "count(*)") {
			injectionDetected = true
		}
		// Extract database names from "[*] database1" pattern
		if strings.HasPrefix(strings.TrimSpace(line), "[*]") {
			parts := strings.Fields(strings.TrimSpace(line))
			if len(parts) >= 2 && !strings.Contains(parts[1], "[") {
				name := parts[1]
				// Filter out common non-database lines
				if !strings.Contains(name, " ") && !strings.HasPrefix(name, "http") {
					dbsDetected = append(dbsDetected, name)
				}
			}
		}
	}

	// Cap output tail to last 8KB
	outputTail := combined
	if len(outputTail) > sqlmapOutputTailCap {
		outputTail = outputTail[len(outputTail)-sqlmapOutputTailCap:]
		// Ensure we don't cut in the middle of a UTF-8 sequence
		for len(outputTail) > 0 && (outputTail[0] & 0xC0) == 0x80 {
			outputTail = outputTail[1:]
		}
	}

	return sqlmapParseResult{
		injectionDetected: injectionDetected,
		dbsDetected:       dbsDetected,
		outputTail:        outputTail,
	}
}

// ---- Testable pure functions ----

// validateSQLMapInput validates the input and returns an error if invalid.
// Used by tests to check validation without sandbox.
func validateSQLMapInput(in sqlmapExecInput) error {
	parsedURL, err := url.Parse(strings.TrimSpace(in.URL))
	if err != nil {
		return errors.New("url must be a valid absolute http/https URL")
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return errors.New("url scheme must be http or https")
	}
	if parsedURL.Host == "" {
		return errors.New("url host is required")
	}

	if len(in.Cookie) > 2048 {
		return errors.New("cookie exceeds 2KB limit")
	}
	if len(in.Data) > 8192 {
		return errors.New("data exceeds 8KB limit")
	}
	if len(in.Param) > 200 {
		return errors.New("param exceeds 200 character limit")
	}
	if in.Technique != "" {
		if len(in.Technique) > 10 {
			return errors.New("technique exceeds 10 character limit")
		}
		for _, c := range in.Technique {
			if !strings.Contains(validTechniques, string(c)) {
				return fmt.Errorf("technique contains invalid character %q; valid: %s", c, validTechniques)
			}
		}
	}
	if len(in.Tamper) > 64 {
		return errors.New("tamper exceeds 64 character limit")
	}
	if in.Level < 0 || in.Level > 5 {
		return errors.New("level must be 1-5")
	}
	if in.Risk < 0 || in.Risk > 3 {
		return errors.New("risk must be 1-3")
	}

	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = "GET"
	}
	mutationMethods := map[string]bool{"POST": true, "PUT": true, "PATCH": true, "DELETE": true}
	needsMutations := in.Dump || mutationMethods[method]
	if needsMutations && !in.AllowMutations {
		return errors.New("this request changes the target: set allow_mutations=true if exploitation is authorized for this task")
	}

	return nil
}

// checkMutationGate checks if allow_mutations is required and returns error if not set.
// Pure function for testing.
func checkMutationGate(in sqlmapExecInput) error {
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = "GET"
	}
	mutationMethods := map[string]bool{"POST": true, "PUT": true, "PATCH": true, "DELETE": true}
	needsMutations := in.Dump || mutationMethods[method]
	if needsMutations && !in.AllowMutations {
		return errors.New("this request changes the target: set allow_mutations=true if exploitation is authorized for this task")
	}
	return nil
}
