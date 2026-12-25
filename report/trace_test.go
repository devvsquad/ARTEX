package report

import (
	"strings"
	"testing"
	"time"
)

func traceFixture() Input {
	at := func(min int) time.Time { return time.Date(2026, 12, 24, 14, min, 0, 0, time.UTC) }
	return Input{
		Title: "trace lab", TaskID: "3", TaskStatus: "done",
		GeneratedAt: at(30),
		Activities: []ActivityLog{
			{ID: 1, CreatedAt: at(0), Worker: "planner", Kind: "tool_use", Tool: "add_intent",
				Input: `{"objective":"sweep ids"}`, NodeID: 222, NodeLabel: "Prove the /data access-control gap"},
			{ID: 2, CreatedAt: at(1), Worker: "work#1", Kind: "tool_use", Tool: "Bash",
				Input:    `{"command":"curl -sS -i http://10.0.0.5/capture"}`,
				Result:   "HTTP/1.1 302 Found\nLocation: http://10.0.0.5/data/1\n",
				ResultID: 3, NodeID: 222, NodeLabel: "Prove the /data access-control gap"},
			{ID: 4, CreatedAt: at(2), Worker: "work#1", Kind: "thinking",
				Input:  "The redirect assigns snapshot 1, so the id space is per-user; sweep 0..10 next.",
				NodeID: 222},
			{ID: 5, CreatedAt: at(3), Worker: "work#1", Kind: "tool_use", Tool: "Bash",
				Input: `{"command":"nmap -Pn 10.0.0.5"}`, Result: "permission denied", ResultID: 6, IsError: true},
			{ID: 7, CreatedAt: at(4), Worker: "work#1", Kind: "result",
				Input: "Flag captured: user.txt read end-to-end."},
			{ID: 8, CreatedAt: at(5), Worker: "work#2", Kind: "tool_use", Tool: "RawHTTP", Input: `{}`},
		},
	}
}

func TestTraceMarkdown(t *testing.T) {
	md := TraceMarkdown(traceFixture())
	for _, want := range []string{
		`title: "Agent trace — trace lab"`,
		`task_id: "3"`,
		"# Agent trace — trace lab",
		"## Planner (orchestration) — 1 entries",
		"## Worker work#1 — 4 entries",
		"## Worker work#2 — 1 entries",
		"### Intent #222 — Prove the /data access-control gap",
		"- `14:00:00` **add_intent**",
		"- `14:01:00` **Bash**",
		"curl -sS -i http://10.0.0.5/capture",
		"HTTP/1.1 302 Found",
		"- `14:02:00` *reasoning* — The redirect assigns snapshot 1",
		"Result (error-flagged):",
		"permission denied",
		"- `14:04:00` *final output* — Flag captured",
		"Totals: 4 tool call(s), 1 reasoning excerpt(s), 1 final output(s).",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("trace missing %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "```bash") {
		t.Errorf("unexpected language-tagged fence leaked from data:\n%s", md)
	}
}

func TestTraceMarkdownEmptyAndTrims(t *testing.T) {
	if md := TraceMarkdown(Input{Title: "empty"}); !strings.Contains(md, "_No activity recorded._") {
		t.Errorf("empty trace missing placeholder:\n%s", md)
	}
	long := Input{Title: "trim", Activities: []ActivityLog{
		{ID: 1, Worker: "work#1", Kind: "tool_use", Tool: "Bash",
			Input:  `{"command":"` + strings.Repeat("x", 3000) + `"}`,
			Result: strings.Repeat("line\n", 10)},
		{ID: 2, Worker: "work#1", Kind: "thinking", Input: strings.Repeat("y", 500)},
	}}
	md := TraceMarkdown(long)
	if !strings.Contains(md, "…") {
		t.Errorf("trimmed trace missing ellipsis marker:\n%s", md)
	}
	if strings.Count(md, "line\n") > 4 {
		t.Errorf("result not trimmed to 3 lines:\n%s", md)
	}
}
