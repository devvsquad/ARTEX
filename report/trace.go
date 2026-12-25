package report

import (
	"fmt"
	"strings"
	"time"
)

// Trace bounds. `shortcut:` the trace is bounded to the newest 1500 activity
// entries with per-entry trims (commands 2000 B, results 3 lines/300 B,
// reasoning 240 chars); raise or page if traces routinely clip.
const (
	traceMaxEntries      = 1500
	traceMaxResultLines  = 3
	traceMaxResultChars  = 300
	traceMaxReasonChars  = 240
	traceMaxIntentLabels = 160
)

// TraceMarkdown renders the per-agent action-and-reasoning trace: every tool
// call with its exact command and result, every reasoning (thinking) excerpt
// between steps, and the final outputs — grouped per worker, in order, with
// intent context headers. Everything is verbatim from the activity store and
// only trimmed for length (marked with …). Planner entries are included: its
// tool calls and reasoning are the "why" behind steering.
func TraceMarkdown(in Input) string {
	var b strings.Builder
	title := nz(in.Title, "Unnamed task")

	b.WriteString("---\n")
	fmt.Fprintf(&b, "title: %s\n", yamlQuote("Agent trace — "+title))
	fmt.Fprintf(&b, "task_id: %s\n", yamlQuote(nz(in.TaskID, "not recorded")))
	fmt.Fprintf(&b, "task_status: %s\n", yamlQuote(nz(in.TaskStatus, "not recorded")))
	fmt.Fprintf(&b, "generated_at: %s\n", yamlQuote(utcStamp(in.GeneratedAt)))
	b.WriteString("tags:\n  - agent-trace\n  - penetration-test\n---\n\n")

	fmt.Fprintf(&b, "# Agent trace — %s\n\n", title)
	acts := in.Activities
	trimmedNote := ""
	if len(acts) > traceMaxEntries {
		trimmedNote = fmt.Sprintf("_Showing the newest %d of %d activity entries._\n\n", traceMaxEntries, len(acts))
		acts = acts[len(acts)-traceMaxEntries:]
	}
	fmt.Fprintf(&b, "Chronological action-and-reasoning log for every agent and worker on this task: exact tool calls and results, the recorded reasoning between steps, and final outputs. Verbatim from the activity store; only trimmed for length (marked with …). Planner steering appears inside tool results as `Blocked by hook:` lines.%s\n", trimmedNote)

	if len(acts) == 0 {
		b.WriteString("_No activity recorded._\n")
		return b.String()
	}

	// Group by worker, preserving first-appearance order.
	type workerTrace struct {
		name    string
		entries []ActivityLog
	}
	var order []string
	byWorker := map[string]*workerTrace{}
	counts := map[string]int{}
	for _, a := range acts {
		w := nz(a.Worker, "unknown")
		t, ok := byWorker[w]
		if !ok {
			t = &workerTrace{name: w}
			byWorker[w] = t
			order = append(order, w)
		}
		t.entries = append(t.entries, a)
		counts[kindLabel(a)]++
	}

	for _, w := range order {
		t := byWorker[w]
		fmt.Fprintf(&b, "## %s — %d entries\n\n", workerHeading(t.name, t.entries), len(t.entries))
		lastNode := int64(0)
		for _, a := range t.entries {
			if a.NodeID > 0 && a.NodeID != lastNode {
				lastNode = a.NodeID
				label := oneLine(a.NodeLabel)
				if label == "" {
					label = "Not recorded"
				}
				fmt.Fprintf(&b, "### Intent #%d — %s\n\n", a.NodeID, mdCell(boundedCell(label, traceMaxIntentLabels)))
			}
			writeTraceEntry(&b, a)
		}
		b.WriteString("\n")
	}

	fmt.Fprintf(&b, "---\n\nTotals: %d tool call(s), %d reasoning excerpt(s), %d final output(s).\n",
		counts["tool"], counts["reasoning"], counts["final"])
	return b.String()
}

func workerHeading(name string, entries []ActivityLog) string {
	if name == "planner" {
		return "Planner (orchestration)"
	}
	return "Worker " + name
}

func kindLabel(a ActivityLog) string {
	switch a.Kind {
	case "tool_use":
		return "tool"
	case "thinking":
		return "reasoning"
	case "result":
		return "final"
	default:
		return "other"
	}
}

func writeTraceEntry(b *strings.Builder, a ActivityLog) {
	stamp := traceStamp(a.CreatedAt)
	switch kindLabel(a) {
	case "tool":
		fmt.Fprintf(b, "- `%s` **%s**\n", stamp, mdCell(a.Tool))
		if cmd := strings.TrimSpace(activityCommand(a.Input)); cmd != "" {
			fmt.Fprintf(b, "  ````\n%s\n  ````\n", boundedCell(cmd, obsidianMaxActivityInput))
		}
		if res := strings.TrimSpace(a.Result); res != "" {
			if a.IsError {
				b.WriteString("  Result (error-flagged):\n")
			} else {
				b.WriteString("  Result:\n")
			}
			fmt.Fprintf(b, "  ````\n%s\n  ````\n", trimLines(res, traceMaxResultLines, traceMaxResultChars))
		}
	case "reasoning":
		fmt.Fprintf(b, "- `%s` *reasoning* — %s\n", stamp, oneLine(boundedCell(a.Input, traceMaxReasonChars)))
	case "final":
		fmt.Fprintf(b, "- `%s` *final output* — %s\n", stamp, oneLine(boundedCell(a.Input, traceMaxReasonChars)))
	default:
		return
	}
	b.WriteString("\n")
}

// trimLines keeps the first maxLines lines up to maxChars total, marking the
// cut with … so the reader can tell verbatim from trimmed.
func trimLines(s string, maxLines, maxChars int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > maxLines {
		lines = append(lines[:maxLines], "…")
	}
	out := strings.Join(lines, "\n")
	if len(out) > maxChars {
		out = truncateUTF8Bytes(out, maxChars) + "…"
	}
	return out
}

func traceStamp(t time.Time) string {
	if t.IsZero() || t.Unix() == 0 {
		return "not recorded"
	}
	return t.UTC().Format("15:04:05")
}
