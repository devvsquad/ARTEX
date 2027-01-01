package db

import (
	"context"
	"fmt"
)

// KEVEntry represents a single CISA KEV catalog entry.
type KEVEntry struct {
	CVEID          string
	DateAdded      string // YYYY-MM-DD
	RansomwareUse  bool
}

// ReplaceKEVEntries replaces the entire KEV catalog in a single transaction.
// It upserts the provided entries and deletes any CVE IDs not present in the batch.
// KEV is small (~1300 rows), so a full replace is safe and simple.
func (d *DB) ReplaceKEVEntries(ctx context.Context, entries []KEVEntry) (int64, error) {
	if len(entries) == 0 {
		// Empty batch: clear the table.
		res, err := d.ExecContext(ctx, `DELETE FROM cve_kev`)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}

	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck

	// Upsert all entries.
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO cve_kev (cve_id, date_added, ransomware_use, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (cve_id) DO UPDATE SET
			date_added = EXCLUDED.date_added,
			ransomware_use = EXCLUDED.ransomware_use,
			updated_at = now()
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	var inserted int64
	for _, e := range entries {
		if e.CVEID == "" {
			continue
		}
		var dateAdded any
		if e.DateAdded != "" {
			dateAdded = e.DateAdded
		}
		res, err := stmt.ExecContext(ctx, e.CVEID, dateAdded, e.RansomwareUse)
		if err != nil {
			return 0, fmt.Errorf("upsert %s: %w", e.CVEID, err)
		}
		n, _ := res.RowsAffected()
		inserted += n
	}

	// Build a list of CVE IDs in the batch for the DELETE-missing step.
	// Use a temporary table to avoid giant IN lists and to keep it one round-trip.
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE kev_batch (cve_id TEXT PRIMARY KEY) ON COMMIT DROP`); err != nil {
		return 0, err
	}
	batchStmt, err := tx.PrepareContext(ctx, `INSERT INTO kev_batch (cve_id) VALUES ($1) ON CONFLICT DO NOTHING`)
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		if e.CVEID != "" {
			if _, err := batchStmt.ExecContext(ctx, e.CVEID); err != nil {
				return 0, err
			}
		}
	}
	batchStmt.Close()

	// Delete rows not in the new batch.
	res, err := tx.ExecContext(ctx, `DELETE FROM cve_kev WHERE cve_id NOT IN (SELECT cve_id FROM kev_batch)`)
	if err != nil {
		return 0, err
	}
	deleted, _ := res.RowsAffected()

	if err := tx.Commit(); err != nil {
		return 0, err
	}

	return inserted - deleted, nil // net change (approximate)
}

// KEVSet returns a membership map for the given CVE IDs.
// Empty input returns an empty map without querying.
func (d *DB) KEVSet(ctx context.Context, cveIDs []string) (map[string]bool, error) {
	result := make(map[string]bool, len(cveIDs))
	if len(cveIDs) == 0 {
		return result, nil
	}

	// Build placeholders for the IN clause.
	placeholders := make([]string, len(cveIDs))
	args := make([]any, len(cveIDs))
	for i, id := range cveIDs {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}

	query := fmt.Sprintf(`SELECT cve_id FROM cve_kev WHERE cve_id IN (%s)`, joinPlaceholders(placeholders))
	rows, err := d.QueryContext(ctx, query, args...)
	if err != nil {
		// Fail-open for enrichment: return empty map on any error.
		// Caller should log at debug level if desired.
		return result, err
	}
	defer rows.Close()

	found := make(map[string]bool)
	for rows.Next() {
		var cveID string
		if err := rows.Scan(&cveID); err != nil {
			return result, err
		}
		found[cveID] = true
	}
	if err := rows.Err(); err != nil {
		return result, err
	}

	// Populate result for all requested IDs.
	for _, id := range cveIDs {
		result[id] = found[id]
	}
	return result, nil
}

// joinPlaceholders joins placeholders with commas.
func joinPlaceholders(ph []string) string {
	if len(ph) == 0 {
		return ""
	}
	result := ph[0]
	for i := 1; i < len(ph); i++ {
		result += "," + ph[i]
	}
	return result
}

// EnsureKEVTable ensures the cve_kev table exists (idempotent).
// Used by the mirror command to guarantee the table before upserts.
func (d *DB) EnsureKEVTable(ctx context.Context) error {
	_, err := d.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS cve_kev (
			cve_id TEXT PRIMARY KEY,
			date_added DATE,
			ransomware_use BOOLEAN NOT NULL DEFAULT FALSE,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`)
	return err
}
