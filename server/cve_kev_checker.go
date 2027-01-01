package server

import (
	"context"

	"github.com/Autumn-27/artex/agent"
)

// kevChecker adapts the pg-backed CISA KEV set (db/cve_kev.go, refreshed by
// cmd/artex-cve-mirror) into the agent tool enrichment hook. A nil pg, a
// missing table or a read error all return nil: the flags are enrichment,
// and must never fail a CVE search.
func (s *Server) kevChecker() agent.KEVChecker {
	if s == nil || s.m == nil || s.m.pg == nil {
		return nil
	}
	pg := s.m.pg
	return func(ctx context.Context, ids []string) map[string]bool {
		if len(ids) == 0 {
			return nil
		}
		set, err := pg.KEVSet(ctx, ids)
		if err != nil {
			return nil
		}
		return set
	}
}
