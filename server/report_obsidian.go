package server

import (
	"encoding/json"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/report"
)

// fillObsidianReport adds the task metadata, scope, goal and activity log that
// the Obsidian (kali-master sections 0-11) template renders. Missing data is
// left empty so the template prints "Not recorded" instead of inventing it.
func (s *Server) fillObsidianReport(t *Task, taskID int64, in *report.Input) {
	in.TaskID = t.ID
	in.TaskStatus = s.resolvedTaskStatus(t)
	if t.CreatedAt > 0 {
		in.StartedAt = time.Unix(t.CreatedAt, 0).UTC()
	}
	if scope, err := s.m.Assets().ListTaskScopeWithSources(taskID); err == nil {
		in.Scope = scope
	}
	if goals, err := t.Store.ListAllByKind(db.KindGoal, 200); err == nil {
		for _, n := range goals {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(n.Payload, &p)
			in.Goals = append(in.Goals, report.GoalRecord{ID: n.ID, State: n.State, Text: p.Text})
		}
	}
	in.Activities = toolUseOnly(s.taskTraceLog(t), 500)
}

// toolUseOnly keeps tool-call entries, newest limit first (entries arrive in
// ascending order), for the Obsidian command log.
func toolUseOnly(entries []report.ActivityLog, limit int) []report.ActivityLog {
	var out []report.ActivityLog
	for _, e := range entries {
		if e.Kind == "tool_use" {
			out = append(out, e)
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// taskTraceLog builds the full action-and-reasoning log: every worker's (and
// the planner's) tool calls paired with their results, thinking excerpts, and
// final outputs, each tagged with the intent it belongs to. This is what the
// trace template renders; the Obsidian command log filters it down.
func (s *Server) taskTraceLog(t *Task) []report.ActivityLog {
	var items []db.Activity
	since := int64(0)
	for {
		page, _, err := t.Store.ActivityList(nil, since, 5000)
		if err != nil {
			return nil
		}
		if len(page) == 0 {
			break
		}
		items = append(items, page...)
		if len(page) < 5000 {
			break
		}
		since = page[len(page)-1].ID
	}

	// Intent labels for the context headers.
	intentLabel := map[int64]string{}
	if intents, err := t.Store.ListAllByKind(db.KindIntent, 500); err == nil {
		for _, n := range intents {
			var p struct {
				Summary string `json:"summary"`
			}
			_ = json.Unmarshal(n.Payload, &p)
			intentLabel[n.ID] = p.Summary
		}
	}

	results := map[string]db.Activity{}
	for _, a := range items {
		if a.Kind == "tool_result" && a.ToolUseID != "" {
			if _, ok := results[a.ToolUseID]; !ok {
				results[a.ToolUseID] = a
			}
		}
	}
	type call struct {
		use, result db.Activity
		hasResult   bool
	}
	var calls []call
	// Everything the trace renders: tool calls, reasoning, final outputs —
	// planner included (its reasoning is the "why" behind steering).
	for _, a := range items {
		if a.Worker == "" {
			continue
		}
		switch a.Kind {
		case "tool_use":
			c := call{use: a}
			if r, ok := results[a.ToolUseID]; ok && a.ToolUseID != "" {
				c.result, c.hasResult = r, true
			}
			calls = append(calls, c)
		case "thinking", "result":
			calls = append(calls, call{use: a})
		}
	}
	// Match report.TraceMarkdown's bound so only the newest entries need their
	// detail blobs loaded.
	const maxEntries = 1500
	if len(calls) > maxEntries {
		calls = calls[len(calls)-maxEntries:]
	}

	ids := make([]int64, 0, len(calls)*2)
	for _, c := range calls {
		ids = append(ids, c.use.ID)
		if c.hasResult {
			ids = append(ids, c.result.ID)
		}
	}
	details := map[int64]string{}
	if det, err := t.Store.ActivityDetailsByIDs(ids); err == nil {
		for _, d := range det {
			details[d.ID] = d.Detail
		}
	}

	out := make([]report.ActivityLog, 0, len(calls))
	for _, c := range calls {
		kind := c.use.Kind
		tool := c.use.Tool
		var result string
		var resultID int64
		var isError bool
		var nodeID int64
		if c.use.NodeID != nil {
			nodeID = *c.use.NodeID
		}
		if kind == "tool_use" {
			if c.hasResult {
				result, resultID, isError = details[c.result.ID], c.result.ID, c.result.IsError
			}
		} else {
			tool = map[string]string{"thinking": "reasoning", "result": "final"}[kind]
		}
		out = append(out, report.ActivityLog{
			ID: c.use.ID, CreatedAt: c.use.CreatedAt, Worker: c.use.Worker,
			Kind: kind, Tool: tool,
			Input: details[c.use.ID], Result: result, ResultID: resultID, IsError: isError,
			NodeID: nodeID, NodeLabel: intentLabel[nodeID],
		})
	}
	return out
}
