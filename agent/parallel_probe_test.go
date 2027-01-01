package agent

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
)

func TestParallelProbeOrderPreservation(t *testing.T) {
	s := newProbeShop(t)
	tool := NewToolSet(nil, "worker").parallelProbe()

	// Three SQLi probes against different endpoints
	in := map[string]any{
		"probes": []any{
			map[string]any{
				"kind": "sqli",
				"probe": map[string]any{
					"request": map[string]any{"url": s.srv.URL + "/text?v=Gifts"},
					"param":   "v",
				},
			},
			map[string]any{
				"kind": "sqli",
				"probe": map[string]any{
					"request": map[string]any{"url": s.srv.URL + "/quiet?v=Gifts"},
					"param":   "v",
				},
			},
			map[string]any{
				"kind": "sqli",
				"probe": map[string]any{
					"request": map[string]any{"url": s.srv.URL + "/number?v=1"},
					"param":   "v",
				},
			},
		},
	}

	var out []parallelProbeResult
	text := s.call(tool, s.ctx, in, &out)

	if len(out) != 3 {
		t.Fatalf("expected 3 results, got %d: %s", len(out), text)
	}

	// Results must be in input order
	for i, r := range out {
		if r.Index != i {
			t.Errorf("result %d has index %d, want %d", i, r.Index, i)
		}
		if r.Kind != "sqli" {
			t.Errorf("result %d kind %q, want sqli", i, r.Kind)
		}
		if r.Error != "" {
			t.Errorf("result %d error: %s", i, r.Error)
		}
		var verdict probeVerdict
		if err := json.Unmarshal(r.Result, &verdict); err != nil {
			t.Errorf("result %d unmarshal: %v", i, err)
			continue
		}
		// Check expected verdicts
		switch i {
		case 0:
			if verdict.Verdict != "confirmed" || verdict.Technique != "error_based" {
				t.Errorf("result 0: want confirmed/error_based, got %s/%s", verdict.Verdict, verdict.Technique)
			}
		case 1:
			if verdict.Verdict != "likely" || verdict.Technique != "evaluated_expression" {
				t.Errorf("result 1: want likely/evaluated_expression, got %s/%s", verdict.Verdict, verdict.Technique)
			}
		case 2:
			if verdict.Verdict != "confirmed" || verdict.Technique != "error_based" {
				t.Errorf("result 2: want confirmed/error_based, got %s/%s", verdict.Verdict, verdict.Technique)
			}
		}
	}
}

func TestParallelProbeBadEntryIsolation(t *testing.T) {
	s := newProbeShop(t)
	tool := NewToolSet(nil, "worker").parallelProbe()

	// Entry 0: valid sqli
	// Entry 1: param that doesn't exist in request (should error)
	// Entry 2: valid sqli
	in := map[string]any{
		"probes": []any{
			map[string]any{
				"kind": "sqli",
				"probe": map[string]any{
					"request": map[string]any{"url": s.srv.URL + "/text?v=Gifts"},
					"param":   "v",
				},
			},
			map[string]any{
				"kind": "sqli",
				"probe": map[string]any{
					"request": map[string]any{"url": s.srv.URL + "/text?w=Gifts"}, // param "v" doesn't exist
					"param":   "v",
				},
			},
			map[string]any{
				"kind": "sqli",
				"probe": map[string]any{
					"request": map[string]any{"url": s.srv.URL + "/number?v=1"},
					"param":   "v",
				},
			},
		},
	}

	var out []parallelProbeResult
	text := s.call(tool, s.ctx, in, &out)

	if len(out) != 3 {
		t.Fatalf("expected 3 results, got %d: %s", len(out), text)
	}

	// Entry 0 should succeed
	if out[0].Error != "" {
		t.Errorf("entry 0 should succeed, got error: %s", out[0].Error)
	}
	var v0 probeVerdict
	json.Unmarshal(out[0].Result, &v0)
	if v0.Verdict != "confirmed" {
		t.Errorf("entry 0 verdict: want confirmed, got %s", v0.Verdict)
	}

	// Entry 1 should have error (param doesn't exist)
	if out[1].Error == "" {
		t.Errorf("entry 1 should have error for missing param: %s", text)
	}
	if out[1].Kind != "sqli" {
		t.Errorf("entry 1 kind: want sqli, got %s", out[1].Kind)
	}

	// Entry 2 should succeed
	if out[2].Error != "" {
		t.Errorf("entry 2 should succeed, got error: %s", out[2].Error)
	}
	var v2 probeVerdict
	json.Unmarshal(out[2].Result, &v2)
	if v2.Verdict != "confirmed" {
		t.Errorf("entry 2 verdict: want confirmed, got %s", v2.Verdict)
	}
}

func TestParallelProbeCap(t *testing.T) {
	s := newProbeShop(t)
	tool := NewToolSet(nil, "worker").parallelProbe()

	// 13 probes - should fail input validation
	probes := make([]any, 13)
	for i := range probes {
		probes[i] = map[string]any{
			"kind": "sqli",
			"probe": map[string]any{
				"request": map[string]any{"url": s.srv.URL + "/text?v=Gifts"},
				"param":   "v",
			},
		}
	}
	in := map[string]any{"probes": probes}

	var out json.RawMessage
	text := s.call(tool, s.ctx, in, &out)

	if out != nil {
		t.Errorf("expected error result, got: %s", text)
	}
	if !contains(text, "1 to 12") && !contains(text, "give 1 to 12") {
		t.Errorf("expected error mentioning 12 limit: %s", text)
	}
}

func TestParallelProbeMixedKinds(t *testing.T) {
	s := newProbeShop(t)
	tool := NewToolSet(nil, "worker").parallelProbe()

	in := map[string]any{
		"probes": []any{
			map[string]any{
				"kind": "sqli",
				"probe": map[string]any{
					"request": map[string]any{"url": s.srv.URL + "/text?v=Gifts"},
					"param":   "v",
				},
			},
			map[string]any{
				"kind": "timing",
				"probe": map[string]any{
					"request": map[string]any{"url": s.srv.URL + "/sleep?v=1"},
					"param":   "v",
					"payload": "1 SLEEP({delay})",
					"delay_s": 1,
				},
			},
		},
	}

	var out []parallelProbeResult
	text := s.call(tool, s.ctx, in, &out)

	if len(out) != 2 {
		t.Fatalf("expected 2 results, got %d: %s", len(out), text)
	}

	// Entry 0: sqli
	if out[0].Kind != "sqli" {
		t.Errorf("entry 0 kind: want sqli, got %s", out[0].Kind)
	}
	if out[0].Error != "" {
		t.Errorf("entry 0 error: %s", out[0].Error)
	}
	var v0 probeVerdict
	json.Unmarshal(out[0].Result, &v0)
	if v0.Verdict != "confirmed" {
		t.Errorf("entry 0 verdict: want confirmed, got %s", v0.Verdict)
	}

	// Entry 1: timing
	if out[1].Kind != "timing" {
		t.Errorf("entry 1 kind: want timing, got %s", out[1].Kind)
	}
	if out[1].Error != "" {
		t.Errorf("entry 1 error: %s", out[1].Error)
	}
	var v1 probeVerdict
	json.Unmarshal(out[1].Result, &v1)
	if v1.Verdict != "confirmed" {
		t.Errorf("entry 1 verdict: want confirmed, got %s", v1.Verdict)
	}
	if v1.DetectableDelayMS < timingMinDetectable || v1.DetectableDelayMS >= 800 {
		t.Errorf("entry 1 detectable delay: %d", v1.DetectableDelayMS)
	}
}

// Helper for string contains check
func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > len(substr) && (s[:len(substr)] == substr || contains(s[1:], substr)))
}

// Verify the tool exists when traffic is recorded
func TestParallelProbeExistsWhileTrafficRecorded(t *testing.T) {
	names := func(ctx context.Context) (out []string) {
		for _, c := range withWireTools(ctx, NewToolSet(nil, "worker"), nil) {
			out = append(out, c.Name())
		}
		return out
	}
	on := names(WithWireRecorder(t.Context(), &fakeWireRecorder{}))
	if !slices.Contains(on, parallelProbeTool) {
		t.Errorf("%s is missing from wire tools", parallelProbeTool)
	}
	if len(names(t.Context())) != 0 {
		t.Error("parallel_probe should only exist when traffic is recorded")
	}
}