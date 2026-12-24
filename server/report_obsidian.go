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
	in.Activities = s.taskActivityLog(t)
}

// taskActivityLog pairs each worker tool_use with its tool_result detail, so
// the report's command log carries the exact command and result excerpt.
func (s *Server) taskActivityLog(t *Task) []report.ActivityLog {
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
	for _, a := range items {
		if a.Kind != "tool_use" || a.Worker == "" || a.Worker == "planner" {
			continue
		}
		c := call{use: a}
		if r, ok := results[a.ToolUseID]; ok && a.ToolUseID != "" {
			c.result, c.hasResult = r, true
		}
		calls = append(calls, c)
	}
	// Match report.ObsidianMarkdown's bound so only the newest calls need their
	// detail blobs loaded.
	const maxCalls = 500
	if len(calls) > maxCalls {
		calls = calls[len(calls)-maxCalls:]
	}

	ids := make([]int64, 0, len(calls)*2)
	for _, c := range calls {
		ids = append(ids, c.use.ID)
		if c.hasResult {
			ids = append(ids, c.result.ID)
		}
	}
	details := map[int64]string{}
	if det, err := t.Store.ActivityByIDs(ids); err == nil {
		for _, d := range det {
			details[d.ID] = d.Detail
		}
	}

	out := make([]report.ActivityLog, 0, len(calls))
	for _, c := range calls {
		entry := report.ActivityLog{ID: c.use.ID, CreatedAt: c.use.CreatedAt, Worker: c.use.Worker, Tool: c.use.Tool, Input: details[c.use.ID]}
		if c.hasResult {
			entry.Result = details[c.result.ID]
			entry.ResultID = c.result.ID
			entry.IsError = c.result.IsError
		}
		out = append(out, entry)
	}
	return out
}
