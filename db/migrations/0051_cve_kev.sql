-- CISA KEV mirror (cve-mirror roadmap): which CVEs are in the Known
-- Exploited Vulnerabilities catalog. Refreshed by cmd/artex-cve-mirror;
-- the agent tools read it to flag results as exploited-in-the-wild.
CREATE TABLE IF NOT EXISTS cve_kev (
    cve_id TEXT PRIMARY KEY,
    date_added DATE,
    ransomware_use BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
