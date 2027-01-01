package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

const (
	parallelProbeTool     = "parallel_probe"
	parallelProbeMaxProbes = 12
	parallelProbeMaxConcurrency = 4
)

type parallelProbeEntry struct {
	Kind  string          `json:"kind"`
	Probe json.RawMessage `json:"probe"`
}

type parallelProbeInput struct {
	Probes []parallelProbeEntry `json:"probes"`
}

type parallelProbeResult struct {
	Index int             `json:"index"`
	Kind  string          `json:"kind"`
	Result json.RawMessage `json:"result,omitempty"`
	Error string          `json:"error,omitempty"`
}

const parallelProbeNote = "Run up to 12 verify_sqli/verify_timing checks in one call (4 at a time in parallel). Use after batch_probe flags several candidate parameters or endpoints: one call decides all of them. Each result carries the same verdicts and exchange ids as the single tools; only 'confirmed' verdicts are evidence."

func (t *ToolSet) parallelProbe() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        parallelProbeTool,
		Description: parallelProbeNote,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"probes": map[string]any{
					"type":        "array",
					"minItems":    1,
					"maxItems":    parallelProbeMaxProbes,
					"description": "Each entry: {kind: \"sqli\"|\"timing\", probe: {...}} where probe fields match verify_sqli or verify_timing input",
					"items": map[string]any{
						"type": "object",
						"required": []any{"kind", "probe"},
						"properties": map[string]any{
							"kind": map[string]any{"type": "string", "enum": []any{"sqli", "timing"}},
							"probe": map[string]any{"type": "object"},
						},
					},
				},
			},
			"required": []any{"probes"},
		},
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in parallelProbeInput
			if err := json.Unmarshal(input, &in); err != nil {
				return actool.Errorf(parallelProbeTool + ": invalid input"), nil
			}
			if len(in.Probes) == 0 || len(in.Probes) > parallelProbeMaxProbes {
				return actool.Errorf(fmt.Sprintf("%s: give 1 to %d probes, got %d", parallelProbeTool, parallelProbeMaxProbes, len(in.Probes))), nil
			}

			results := make([]parallelProbeResult, len(in.Probes))
			var wg sync.WaitGroup
			sem := make(chan struct{}, min(parallelProbeMaxConcurrency, len(in.Probes)))

			for i, entry := range in.Probes {
				if entry.Kind != "sqli" && entry.Kind != "timing" {
					results[i] = parallelProbeResult{Index: i, Kind: entry.Kind, Error: "kind must be \"sqli\" or \"timing\""}
					continue
				}

				wg.Add(1)
				sem <- struct{}{}
				go func(idx int, e parallelProbeEntry) {
					defer wg.Done()
					defer func() { <-sem }()
					defer func() {
						if r := recover(); r != nil {
							results[idx] = parallelProbeResult{Index: idx, Kind: e.Kind, Error: fmt.Sprintf("panic: %v", r)}
						}
					}()

					entryCtx, cancel := context.WithTimeout(ctx, authMatrixMaxRun)
					defer cancel()
					defer intercept.StartStatefulHeartbeat(entryCtx)()

					var result any
					var err error

					switch e.Kind {
					case "sqli":
						var probeIn probeRequest
						if unmarshalErr := json.Unmarshal(e.Probe, &probeIn); unmarshalErr != nil {
							err = fmt.Errorf("probe unmarshal: %w", unmarshalErr)
						} else {
							result, err = runVerifySQLi(entryCtx, probeIn)
						}
					case "timing":
						var probeIn verifyTimingInput
						if unmarshalErr := json.Unmarshal(e.Probe, &probeIn); unmarshalErr != nil {
							err = fmt.Errorf("probe unmarshal: %w", unmarshalErr)
						} else {
							result, err = runVerifyTiming(entryCtx, probeIn)
						}
					}

					if err != nil {
						results[idx] = parallelProbeResult{Index: idx, Kind: e.Kind, Error: err.Error()}
						return
					}

					var b bytes.Buffer
					enc := json.NewEncoder(&b)
					enc.SetEscapeHTML(false)
					if err := enc.Encode(result); err != nil {
						results[idx] = parallelProbeResult{Index: idx, Kind: e.Kind, Error: "result could not be encoded"}
						return
					}
					results[idx] = parallelProbeResult{Index: idx, Kind: e.Kind, Result: json.RawMessage(bytes.TrimSpace(b.Bytes()))}
				}(i, entry)
			}

			wg.Wait()

			slices.SortFunc(results, func(a, b parallelProbeResult) int {
				return a.Index - b.Index
			})

			var b bytes.Buffer
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			if err := enc.Encode(results); err != nil {
				return actool.Errorf(parallelProbeTool + ": results could not be encoded"), nil
			}
			env := newDataEnvelope()
			return actool.Text(parallelProbeNote + env.intro() + "\n\n" + env.wrap(parallelProbeTool, strings.TrimSpace(b.String()))), nil
		},
	})
}