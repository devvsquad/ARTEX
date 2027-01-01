package agent

import (
	"context"
)

// KEVChecker reports which CVE ids are in the locally mirrored CISA KEV
// catalog (db/cve_kev.go). Nil = enrichment disabled (results unchanged).
type KEVChecker func(ctx context.Context, cveIDs []string) map[string]bool

// SetKEVChecker wires a KEV membership checker into the ToolSet.
// The checker is set once at construction time and must be safe for
// concurrent reads (the provided db-backed implementation is).
// Call this before any agent runs that use cve_search.
func (t *ToolSet) SetKEVChecker(fn KEVChecker) { t.kevChecker = fn }
