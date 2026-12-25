package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// GET /api/report?template=obsidian returns the kali-master-skill sections 0-11
// Obsidian document with task scope, goals and paired worker activity, while the
// default report format stays unchanged.
func TestReportObsidianTemplate(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	task, err := m.CreateTask("obsidian lab", "Exploit the lab host", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	defer func() { _ = m.pg.DeleteTask(taskID) }()

	if _, err := m.pg.Exec(`INSERT INTO task_scope(task_id, kind, net, source, reason, approved_by_operator)
		VALUES($1, 'ip', $2::cidr, 'manual', 'fixture scope', TRUE)`, taskID, "10.129.8.141/32"); err != nil {
		t.Fatal(err)
	}
	if _, err := task.Store.AddNode(db.KindGoal, map[string]any{"text": "Capture root flag"}, 0, "met", "planner", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := task.Store.AddNode(db.KindFinding, map[string]any{
		"vulnclass": "cwe-639", "name": "IDOR", "severity": "critical",
		"summary": "admin pcap exposed", "evidence": map[string]any{"poc": "GET /data/0 -> 200"},
	}, 0, "confirmed", "worker", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := task.Store.AppendActivity(db.Activity{
		Worker: "work#1", Kind: "tool_use", Tool: "Bash", ToolUseID: "call-1",
		Detail: `{"command":"nmap -sV 10.129.8.141"}`,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := task.Store.AppendActivity(db.Activity{
		Worker: "work#1", Kind: "tool_result", Tool: "Bash", ToolUseID: "call-1",
		Detail: "22/tcp open ssh\n21/tcp open ftp",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := task.Store.AppendActivity(db.Activity{
		Worker: "work#1", Kind: "thinking",
		Detail: "Three open ports; web first, then credentials.",
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())
	defer stopTestServer(t, s, cancel)
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	get := func(url string) string {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", url, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}

	md := get("/api/report?task=" + task.ID + "&template=obsidian")
	for _, want := range []string{
		"---\ntitle: ",
		`task_id: "` + task.ID + `"`,
		"## 0. Document control",
		"## 11. Completion checklist",
		"10.129.8.141/32",
		"Capture root flag",
		"nmap -sV 10.129.8.141",
		"22/tcp open ssh<br>21/tcp open ftp",
		"### F-01 — IDOR",
		"- **CVSS 3.1**: Not recorded",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("obsidian report missing %q", want)
		}
	}

	standard := get("/api/report?task=" + task.ID)
	if strings.HasPrefix(standard, "---\n") {
		t.Errorf("default report unexpectedly rendered the Obsidian frontmatter")
	}
	if !strings.Contains(standard, "# Penetration Test Report — obsidian lab") {
		t.Errorf("default report changed:\n%s", standard)
	}

	trace := get("/api/report?task=" + task.ID + "&template=trace")
	for _, want := range []string{
		`title: "Agent trace — obsidian lab"`,
		"# Agent trace — obsidian lab",
		"## Worker work#1",
		"**Bash**",
		"nmap -sV 10.129.8.141",
		"22/tcp open ssh",
		"*reasoning* — Three open ports; web first, then credentials.",
	} {
		if !strings.Contains(trace, want) {
			t.Errorf("trace missing %q:\n%s", want, trace)
		}
	}
}
