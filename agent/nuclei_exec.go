package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

var allowedSeverities = map[string]bool{
	"info":      true,
	"low":       true,
	"medium":    true,
	"high":      true,
	"critical":  true,
}

const (
	nucleiDefaultTimeoutMS      = 300000
	nucleiMaxTimeoutMS          = 900000
	nucleiDefaultMaxResults     = 25
	nucleiMaxMaxResults         = 100
	nucleiBinaryCheckTimeoutMS  = 5000
	nucleiStderrTailMaxBytes    = 2048
	nucleiResultFieldMaxChars   = 200
)

type nucleiExecInput struct {
	Target     string `json:"target"`
	CVEID      string `json:"cve_id,omitempty"`
	Tags       string `json:"tags,omitempty"`
	Severity   string `json:"severity,omitempty"`
	Templates  string `json:"templates,omitempty"`
	MaxResults int    `json:"max_results,omitempty"`
	TimeoutMS  int    `json:"timeout_ms,omitempty"`
}

type nucleiExecResult struct {
	TemplateID  string   `json:"template_id"`
	Name        string   `json:"name"`
	Severity    string   `json:"severity"`
	MatchedAt   string   `json:"matched_at"`
	Extracted   []string `json:"extracted,omitempty"`
	CurlCommand string   `json:"curl_command,omitempty"`
	Type        string   `json:"type"`
}

type nucleiExecOutput struct {
	Matched    int               `json:"matched"`
	Shown      int               `json:"shown"`
	Truncated  bool              `json:"truncated"`
	Results    []nucleiExecResult `json:"results"`
	StderrTail string            `json:"stderr_tail,omitempty"`
}

func (t *ToolSet) nucleiExec() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "nuclei_exec",
		Description: "Run the nuclei vulnerability scanner inside the task sandbox with structured JSONL output. " +
			"Uses templates available inside the task sandbox (offline; never downloads templates). " +
			"Provide a cve_id to verify one specific CVE from cve_search/cve_lookup, or tags/severity to scan a class of vulnerabilities. " +
			"Every finding reported should be recorded via report_finding with the matched-at URL and extracted evidence. " +
			"The target must be in task scope.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"target": map[string]any{
					"type":        "string",
					"description": "absolute http/https URL to scan (required)",
				},
				"cve_id": map[string]any{
					"type":        "string",
					"description": "exact CVE identifier, e.g. CVE-2024-1234; filters with nuclei -id (mutually exclusive with templates)",
				},
				"tags": map[string]any{
					"type":        "string",
					"description": "comma-separated tags to filter templates, e.g. cve,rce (combinable with cve_id or templates)",
				},
				"severity": map[string]any{
					"type":        "string",
					"description": "comma-separated severities: info,low,medium,high,critical (combinable with cve_id or templates)",
				},
				"templates": map[string]any{
					"type":        "string",
					"description": "template path/glob inside the task workspace; validates as relative path with no '..' (mutually exclusive with cve_id)",
				},
				"max_results": map[string]any{
					"type":        "integer",
					"description": "display cap (default 25, max 100)",
					"minimum":     1,
					"maximum":     nucleiMaxMaxResults,
				},
				"timeout_ms": map[string]any{
					"type":        "integer",
					"description": "execution timeout in milliseconds (default 300000, max 900000)",
					"minimum":     1000,
					"maximum":     nucleiMaxTimeoutMS,
				},
			},
			"required": []any{"target"},
		},
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in nucleiExecInput
			if err := json.Unmarshal(input, &in); err != nil {
				return actool.Errorf("nuclei_exec: invalid input: " + err.Error()), nil
			}

			// Validate input
			if err := validateNucleiExecInput(&in); err != nil {
				return actool.Errorf("nuclei_exec: " + err.Error()), nil
			}

			// Pre-execution checks
			if err := preflightNucleiExec(ctx, in.Target); err != nil {
				return actool.Errorf("nuclei_exec: " + err.Error()), nil
			}

			// Build argv
			argv, err := buildNucleiArgv(in)
			if err != nil {
				return actool.Errorf("nuclei_exec: " + err.Error()), nil
			}

			// Execute in sandbox
			timeoutMS := in.TimeoutMS
			if timeoutMS == 0 {
				timeoutMS = nucleiDefaultTimeoutMS
			}
			if timeoutMS > nucleiMaxTimeoutMS {
				timeoutMS = nucleiMaxTimeoutMS
			}

			if err := intercept.CheckStatefulTool(ctx, "nuclei_exec", input, "", ""); err != nil {
				return actool.Errorf("nuclei_exec: " + err.Error()), nil
			}
			stopHeartbeat := intercept.StartStatefulHeartbeat(ctx)
			defer stopHeartbeat()

			resp, err := execInSandbox(ctx, argv, "", timeoutMS, nil, true)
			if err != nil {
				return actool.Errorf("nuclei_exec: sandbox execution failed: " + err.Error()), nil
			}

			// Parse output
			maxResults := in.MaxResults
			if maxResults == 0 {
				maxResults = nucleiDefaultMaxResults
			}
			if maxResults > nucleiMaxMaxResults {
				maxResults = nucleiMaxMaxResults
			}

			results := parseNucleiJSONL(resp.Stdout, maxResults)
			matched := len(results)
			shown := matched
			truncated := false
			if matched > maxResults {
				results = results[:maxResults]
				shown = maxResults
				truncated = true
			}

			// Build output
			out := nucleiExecOutput{
				Matched:   matched,
				Shown:     shown,
				Truncated: truncated,
				Results:   results,
			}

			// Include stderr tail only on non-zero exit with no results
			if resp.ExitCode != 0 && matched == 0 && resp.Stderr != "" {
				stderr := resp.Stderr
				if len(stderr) > nucleiStderrTailMaxBytes {
					stderr = stderr[len(stderr)-nucleiStderrTailMaxBytes:]
				}
				out.StderrTail = stderr
			}

			env := newDataEnvelope()
			b, _ := json.Marshal(out)
			return actool.Text(env.intro() + "\n\n" + env.wrap("nuclei_exec", string(b))), nil
		},
	})
}

func validateNucleiExecInput(in *nucleiExecInput) error {
	target := strings.TrimSpace(in.Target)
	if target == "" {
		return errors.New("target is required")
	}
	// Must be absolute http/https URL
	u, err := parseAbsHTTPURL(target)
	if err != nil {
		return fmt.Errorf("target must be an absolute http/https URL: %w", err)
	}
	in.Target = u

	cveID := strings.TrimSpace(in.CVEID)
	templates := strings.TrimSpace(in.Templates)

	// At most one of cve_id and templates
	if cveID != "" && templates != "" {
		return errors.New("cve_id and templates are mutually exclusive; provide at most one")
	}

	// Validate CVE ID pattern (use existing cveLookupIDPattern from cve_lookup.go)
	if cveID != "" {
		if !cveLookupIDPattern.MatchString(cveID) {
			return errors.New("cve_id must look like CVE-2024-1234")
		}
		in.CVEID = strings.ToUpper(cveID)
	}

	// Validate templates path: relative, no .., not absolute
	if templates != "" {
		if filepath.IsAbs(templates) {
			return errors.New("templates must be a relative path inside the task workspace")
		}
		if !filepath.IsLocal(templates) {
			return errors.New("templates path must not contain '..' segments")
		}
		// Additional check for .. segments
		if strings.Contains(templates, "..") {
			return errors.New("templates path must not contain '..' segments")
		}
		in.Templates = templates
	}

	// Validate severity values
	if severity := strings.TrimSpace(in.Severity); severity != "" {
		parts := strings.Split(severity, ",")
		for _, p := range parts {
			p = strings.TrimSpace(strings.ToLower(p))
			if p == "" {
				continue
			}
			if !allowedSeverities[p] {
				return fmt.Errorf("invalid severity %q; allowed: info,low,medium,high,critical", p)
			}
		}
		in.Severity = strings.Join(parts, ",")
	}

	// Tags just pass through (comma-separated)
	if tags := strings.TrimSpace(in.Tags); tags != "" {
		in.Tags = tags
	}

	return nil
}

func parseAbsHTTPURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("scheme must be http or https")
	}
	if u.Host == "" {
		return "", errors.New("host is required")
	}
	return u.String(), nil
}

func preflightNucleiExec(ctx context.Context, target string) error {
	// 1. URL gate: intercept.GateRenderedURL + SandboxEgressPolicy.CheckURL
	if res := intercept.GateRenderedURL(ctx, "nuclei_exec", target); res.Code != "" {
		return errors.New(guardTargetBlockMessage(res))
	}
	pol := SandboxEgressPolicy(ctx)
	if pol == nil {
		return errors.New("sandbox nuclei_exec blocked: missing task egress policy")
	}
	if err := pol.CheckURL(ctx, target); err != nil {
		return fmt.Errorf("sandbox nuclei_exec blocked: %w", err)
	}

	// 2. Sandbox availability
	if SandboxContextMissing(ctx) {
		return errors.New("nuclei_exec cannot run here: this standalone conversation has no sandbox execution context, and ARTEX_SANDBOX=required allows no local fallback")
	}

	// 3. Binary check
	probeCtx, cancel := context.WithTimeout(ctx, time.Duration(nucleiBinaryCheckTimeoutMS)*time.Millisecond)
	defer cancel()
	resp, err := execInSandbox(probeCtx, []string{"sh", "-c", "command -v nuclei"}, "", nucleiBinaryCheckTimeoutMS, nil, false)
	if err != nil {
		return errors.New("nuclei is not installed in this task environment. Use cve_search/cve_lookup for CVE reference and verify the vulnerability manually, or report the missing dependency.")
	}
	if resp.TimedOut || resp.ExitCode != 0 {
		return errors.New("nuclei is not installed in this task environment. Use cve_search/cve_lookup for CVE reference and verify the vulnerability manually, or report the missing dependency.")
	}

	return nil
}

func buildNucleiArgv(in nucleiExecInput) ([]string, error) {
	argv := []string{"nuclei", "-jsonl", "-silent", "-nc", "-target", in.Target}

	if in.CVEID != "" {
		argv = append(argv, "-id", in.CVEID)
	}
	if in.Templates != "" {
		argv = append(argv, "-t", in.Templates)
	}
	if in.Tags != "" {
		argv = append(argv, "-tags", in.Tags)
	}
	if in.Severity != "" {
		argv = append(argv, "-severity", in.Severity)
	}
	// Hardcoded request timeout for nuclei's internal HTTP client
	argv = append(argv, "-timeout", "15")

	return argv, nil
}

func parseNucleiJSONL(stdout string, max int) []nucleiExecResult {
	var results []nucleiExecResult
	lines := strings.Split(stdout, "\n")

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		var raw map[string]any
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			// Skip non-JSON lines (banner, etc.)
			continue
		}

		// Skip empty objects
		if len(raw) == 0 {
			continue
		}

		r := nucleiExecResult{
			TemplateID:  getString(raw, "template-id"),
			Name:        getString(raw, "info.name"),
			Severity:    getString(raw, "info.severity"),
			MatchedAt:   getString(raw, "matched-at"),
			Type:        getString(raw, "type"),
		}

		// Extracted results
		if extracted, ok := raw["extracted-results"].([]any); ok {
			for _, v := range extracted {
				if s, ok := v.(string); ok {
					r.Extracted = append(r.Extracted, truncate(s, nucleiResultFieldMaxChars))
				}
			}
		}

		// Curl command (omit if empty)
		if curl := getString(raw, "curl-command"); curl != "" {
			r.CurlCommand = truncate(curl, nucleiResultFieldMaxChars)
		}

		// Cap name
		r.Name = truncate(r.Name, nucleiResultFieldMaxChars)

		results = append(results, r)

		if len(results) >= max {
			break
		}
	}

	return results
}

func getString(m map[string]any, path string) string {
	parts := strings.Split(path, ".")
	var current any = m
	for i, p := range parts {
		if mm, ok := current.(map[string]any); ok {
			current = mm[p]
		} else {
			return ""
		}
		if i == len(parts)-1 {
			if s, ok := current.(string); ok {
				return s
			}
		}
	}
	return ""
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func guardTargetBlockMessage(res intercept.TargetResult) string {
	// Copy of guard.TargetBlockMessage logic (avoid importing guard cycle)
	msg := "target blocked by task policy (" + res.Code + ")"
	if res.Reason != "" {
		msg += ": " + res.Reason
	}
	return msg
}
