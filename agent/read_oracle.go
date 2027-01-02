package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/wire"
	acperm "github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// read_oracle: systematic enumeration through a file-read primitive. Given a
// transport that reads ONE path per call — an HTTP template (a RawHTTP-shaped
// request with {PATH} substituted, executed through the task traffic recorder
// with all its gates) or a sandbox command template — it characterizes the
// oracle (content vs empty vs error), walks a prioritized path list exactly
// once per path, dedupes identical answers, and returns the privilege map.
// The companion skill (primitive-enumeration) documents the discipline; this
// tool enforces it in code.

const (
	readOracleTool        = "read_oracle"
	readOracleMaxProbes   = 25
	readOracleMaxPathLen  = 512
	readOracleSnippetCap  = 400
	readOracleReadCap     = 16 << 10
	readOracleTimeoutMS   = 15000
	readOracleHashSkipsNS = 0
)

// linuxOraclePaths is the prioritized probe list (identity → configs → flags).
var linuxOraclePaths = []string{
	"/etc/passwd",
	"/etc/hostname",
	"/proc/self/status",
	"/proc/1/cgroup",
	"/etc/hosts",
	"/etc/ssh/sshd_config",
	"/etc/crontab",
	"/etc/systemd/system/multi-user.target.wants/sshd.service",
	"/root/root.txt",
	"/home/user/user.txt",
	"/root/.bash_history",
	"/etc/nginx/nginx.conf",
}

var windowsOraclePaths = []string{
	`C:\Windows\win.ini`,
	`C:\Windows\System32\drivers\etc\hosts`,
	`C:\inetpub\wwwroot\web.config`,
	`C:\Windows\System32\config\SAM`,
	`C:\Users\Administrator\Desktop\root.txt`,
	`C:\Users\Administrator\Desktop\user.txt`,
}

func readOracleDefaultPaths(osName string) []string {
	if strings.EqualFold(osName, "windows") {
		return windowsOraclePaths
	}
	return linuxOraclePaths
}

type readOracleProbe struct {
	Path    string `json:"path"`
	Class   string `json:"class"` // content | empty | error
	Bytes   int    `json:"bytes,omitempty"`
	Content string `json:"content,omitempty"` // full content in read mode; snippet in scan
	Note    string `json:"note,omitempty"`
}

type readOracleInput struct {
	Transport string `json:"transport"` // http | command
	OS        string `json:"os,omitempty"`
	Mode      string `json:"mode,omitempty"` // scan (default) | read
	// http transport: one request per path; {PATH} is substituted in the URL,
	// header values and the body. Executed through the task traffic recorder
	// (RawHTTP path), so every probe is recorded and gated.
	Method       string        `json:"method,omitempty"`
	URL          string        `json:"url,omitempty"`
	Headers      []wire.Header `json:"headers,omitempty"`
	BodyTemplate string        `json:"body_template,omitempty"`
	// command transport: one sandbox execution per path; {PATH} substituted.
	CommandTemplate string `json:"command_template,omitempty"`
	// both:
	Paths     []string `json:"paths,omitempty"`
	ReadPath  string   `json:"read_path,omitempty"`
	MaxProbes int      `json:"max_probes,omitempty"`
	TimeoutMS int      `json:"timeout_ms,omitempty"`
}

func (in readOracleInput) validate() error {
	if len(in.URL) > 2048 || len(in.CommandTemplate) > 2048 || len(in.BodyTemplate) > 65536 {
		return fmt.Errorf("%s: url/command/body template exceeds size limits", readOracleTool)
	}
	if in.TimeoutMS < 0 || in.TimeoutMS > 60000 {
		return errors.New("timeout_ms must be 0..60000")
	}
	if in.MaxProbes < 0 || in.MaxProbes > readOracleMaxProbes {
		return fmt.Errorf("max_probes must be 0..%d", readOracleMaxProbes)
	}
	for _, p := range append(append([]string{}, in.Paths...), in.ReadPath) {
		if len(p) > readOracleMaxPathLen {
			return fmt.Errorf("path exceeds %d bytes", readOracleMaxPathLen)
		}
	}
	switch in.Transport {
	case "http":
		u, err := url.Parse(in.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("http transport requires an absolute http/https url")
		}
		if !strings.Contains(in.URL, "{PATH}") && !strings.Contains(in.BodyTemplate, "{PATH}") && !readOracleHeadersContainPath(in.Headers) {
			return errors.New("the http template must reference {PATH} in the url, a header value or the body")
		}
		if in.Mode == "read" && in.ReadPath == "" {
			return errors.New("read mode requires read_path")
		}
	case "command":
		if !strings.Contains(in.CommandTemplate, "{PATH}") {
			return errors.New("the command template must contain {PATH}")
		}
		if in.Mode == "read" && in.ReadPath == "" {
			return errors.New("read mode requires read_path")
		}
	default:
		return errors.New("transport must be http | command")
	}
	return nil
}

func readOracleHeadersContainPath(hs []wire.Header) bool {
	for _, h := range hs {
		if strings.Contains(h.Value, "{PATH}") {
			return true
		}
	}
	return false
}

func readOracleSub(s, path string) string { return strings.ReplaceAll(s, "{PATH}", path) }

// readOracleClassify turns one raw read result into a classified probe.
func readOracleClassify(path, content string, readErr error, full bool) readOracleProbe {
	p := readOracleProbe{Path: path}
	if readErr != nil {
		p.Class = "error"
		p.Note = readErr.Error()
		return p
	}
	p.Bytes = len(content)
	if strings.TrimSpace(content) == "" {
		p.Class = "empty"
		return p
	}
	p.Class = "content"
	sum := sha256.Sum256([]byte(content))
	p.Content = hex.EncodeToString(sum[:8]) // dedup fingerprint (scan mode)
	if full {
		p.Content = content
	} else {
		p.Content = content
		if len(p.Content) > readOracleSnippetCap {
			p.Content = p.Content[:readOracleSnippetCap]
		}
	}
	return p
}

// readOracleHTTPRequests builds one gated wire request per path.
func readOracleHTTPRequests(in readOracleInput, paths []string) ([]wire.RawHTTPRequest, error) {
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = "GET"
	}
	reqs := make([]wire.RawHTTPRequest, 0, len(paths))
	for _, path := range paths {
		reqs = append(reqs, wire.RawHTTPRequest{
			Method:  method,
			URL:     readOracleSub(in.URL, path),
			Headers: readOracleSubHeaders(in.Headers, path),
			Body:    []byte(readOracleSub(in.BodyTemplate, path)),
		})
	}
	return reqs, nil
}

func readOracleSubHeaders(hs []wire.Header, path string) []wire.Header {
	if len(hs) == 0 {
		return nil
	}
	out := make([]wire.Header, 0, len(hs))
	for _, h := range hs {
		out = append(out, wire.Header{Name: h.Name, Value: readOracleSub(h.Value, path)})
	}
	return out
}

// readOracleCommandRuns executes the templated command for one path inside the
// task sandbox and returns (stdout, err). The gate runs on the rendered command
// so the egress/intercept layer sees every probe.
func (t *ToolSet) readOracleCommandRun(ctx context.Context, in readOracleInput, path string, timeoutMS int) (string, error) {
	rendered := readOracleSub(in.CommandTemplate, path)
	if res := intercept.GateRenderedCommand(ctx, readOracleTool, rendered); res.Code != "" {
		return "", fmt.Errorf("blocked by task target policy (%s): %s", res.Code, res.Reason)
	}
	resp, err := execInSandbox(ctx, []string{"sh", "-c", rendered}, "", timeoutMS, nil, false)
	if err != nil {
		return "", err
	}
	if resp.TimedOut {
		return "", errors.New("command timed out")
	}
	if resp.ExitCode != 0 && strings.TrimSpace(resp.Stdout) == "" {
		return "", fmt.Errorf("exit %d: %s", resp.ExitCode, strings.TrimSpace(resp.Stderr))
	}
	return resp.Stdout, nil
}

func (t *ToolSet) readOracle() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: readOracleTool,
		Description: "Systematic file-read enumeration through a read primitive. Give a transport that reads ONE path per call — an HTTP request template ({PATH} substituted, sent through the task traffic recorder) or a sandbox command template (e.g. 'cat {PATH}') — and it characterizes the oracle (content vs empty vs error), walks a prioritized path list exactly once per path (identity → configs → flags), dedupes identical answers and returns the privilege map. scan mode probes the list; read mode returns one path's full content (16KB). Enforces the primitive-enumeration discipline in code: no duplicate probes, no guessing.",
		Schema: obj(map[string]any{
			"transport":        map[string]any{"type": "string", "enum": []any{"http", "command"}, "description": "how one read is performed"},
			"os":               map[string]any{"type": "string", "enum": []any{"linux", "windows"}, "description": "selects the default probe list (default linux)"},
			"mode":             map[string]any{"type": "string", "enum": []any{"scan", "read"}, "description": "scan the prioritized path list, or read one path fully"},
			"method":           str("http: HTTP method (default GET)"),
			"url":              str("http: absolute URL containing {PATH} (e.g. http://host/read?file={PATH})"),
			"headers":          map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"name": str("header name"), "value": str("header value, may contain {PATH}")}, "required": []any{"name", "value"}}, "description": "http: request headers; values may contain {PATH}"},
			"body_template":    str("http: request body template containing {PATH} (e.g. the XML carrier of an XXE)"),
			"command_template": str("command: sandbox shell template containing {PATH} (e.g. 'cat {PATH}')"),
			"paths":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "custom probe paths; omit to use the prioritized default list for the OS"},
			"read_path":        str("read mode: the single path to return fully"),
			"max_probes":       intp("scan cap (default 25, max 25)"),
			"timeout_ms":       intp("per-probe timeout (default 15000, max 60000)"),
		}, "transport"),
		Permissions: func(context.Context, json.RawMessage, acperm.Context) acperm.Decision {
			return acperm.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in readOracleInput
			if err := json.Unmarshal(input, &in); err != nil {
				return actool.Errorf(readOracleTool + ": invalid input"), nil
			}
			if err := in.validate(); err != nil {
				return actool.Errorf(readOracleTool + ": " + err.Error()), nil
			}
			out, err := t.readOracleRun(ctx, in)
			if err != nil {
				return actool.Errorf(readOracleTool + ": " + err.Error()), nil
			}
			b, err := json.Marshal(out)
			if err != nil {
				return actool.Errorf(readOracleTool + ": could not encode result"), nil
			}
			env := newDataEnvelope()
			return actool.Text(env.intro() + "\n\n" + env.wrap(readOracleTool, string(b))), nil
		},
	})
}

func (t *ToolSet) readOracleRun(ctx context.Context, in readOracleInput) (map[string]any, error) {
	timeoutMS := in.TimeoutMS
	if timeoutMS <= 0 {
		timeoutMS = readOracleTimeoutMS
	}
	switch in.Transport {
	case "http":
		return t.readOracleRunHTTP(ctx, in, timeoutMS)
	default:
		return t.readOracleRunCommand(ctx, in, timeoutMS)
	}
}

func (t *ToolSet) readOracleRunHTTP(ctx context.Context, in readOracleInput, timeoutMS int) (map[string]any, error) {
	if WireRecorderFrom(ctx) == nil {
		return nil, errors.New("http transport requires task traffic recording (the probes run as recorded RawHTTP requests)")
	}
	paths, err := in.probeList()
	if err != nil {
		return nil, err
	}
	probes := make([]readOracleProbe, 0, len(paths))
	seenSHA := map[string]string{} // content fingerprint -> first path (dedup identical answers)
	for _, path := range paths {
		full := in.Mode == "read" && path == in.ReadPath
		req, rerr := readOracleHTTPRequests(in, []string{path})
		if rerr != nil {
			probes = append(probes, readOracleClassify(path, "", rerr, full))
			continue
		}
		if err := validateWireRequests(ctx, readOracleTool, req); err != nil {
			probes = append(probes, readOracleClassify(path, "", err, full))
			continue
		}
		results, err := wire.DoRawHTTPSequence(ctx, req, wirePolicyDial(ctx, readOracleTool))
		if err != nil && len(results) == 0 {
			probes = append(probes, readOracleClassify(path, "", err, full))
			continue
		}
		content := ""
		if len(results) > 0 {
			content = string(results[0].Body)
		}
		p := readOracleClassify(path, content, nil, full)
		if p.Class == "content" && !full {
			if first, dup := seenSHA[p.Content]; dup && p.Content != "" {
				p.Note = "identical answer to " + first + " (template echo? verify the primitive resolves {PATH})"
			} else {
				seenSHA[p.Content] = path
			}
		}
		probes = append(probes, p)
	}
	return readOracleSummarize(in, probes), nil
}

func (t *ToolSet) readOracleRunCommand(ctx context.Context, in readOracleInput, timeoutMS int) (map[string]any, error) {
	if SandboxContextMissing(ctx) {
		return nil, errors.New("command transport needs a task sandbox context")
	}
	paths, err := in.probeList()
	if err != nil {
		return nil, err
	}
	probes := make([]readOracleProbe, 0, len(paths))
	seenSHA := map[string]string{}
	for _, path := range paths {
		full := in.Mode == "read" && path == in.ReadPath
		content, rerr := t.readOracleCommandRun(ctx, in, path, timeoutMS)
		p := readOracleClassify(path, content, rerr, full)
		if p.Class == "content" && !full {
			if first, dup := seenSHA[p.Content]; dup && p.Content != "" {
				p.Note = "identical answer to " + first + " (template echo? verify the primitive resolves {PATH})"
			} else {
				seenSHA[p.Content] = path
			}
		}
		probes = append(probes, p)
	}
	return readOracleSummarize(in, probes), nil
}

func (in readOracleInput) probeList() ([]string, error) {
	if in.Mode == "read" {
		return []string{in.ReadPath}, nil
	}
	paths := in.Paths
	if len(paths) == 0 {
		paths = readOracleDefaultPaths(in.OS)
	}
	max := in.MaxProbes
	if max <= 0 {
		max = readOracleMaxProbes
	}
	if len(paths) > max {
		paths = paths[:max]
	}
	if len(paths) == 0 {
		return nil, errors.New("no paths to probe")
	}
	return paths, nil
}

// readOracleSummarize builds the privilege-map summary: content paths, the
// empty boundary, and the dedup warnings, in the data envelope.
func readOracleSummarize(in readOracleInput, probes []readOracleProbe) map[string]any {
	content, empty, errCount := 0, 0, 0
	contentPaths := []string{}
	for _, p := range probes {
		switch p.Class {
		case "content":
			content++
			contentPaths = append(contentPaths, p.Path)
		case "empty":
			empty++
		default:
			errCount++
		}
	}
	return map[string]any{
		"mode":           map[bool]string{true: "read", false: "scan"}[in.Mode == "read"],
		"transport":      in.Transport,
		"probes":         probes,
		"content_count":  content,
		"empty_count":    empty,
		"error_count":    errCount,
		"content_paths":  contentPaths,
		"note":           "content = file existed and was readable; empty = missing or unreadable (the privilege boundary); probe each real user's home exactly once — read_oracle never re-probes a known answer",
	}
}
