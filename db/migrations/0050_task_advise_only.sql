-- PNPT mode: a task flagged advise_only turns its agents into examination
-- advisors — they output commands, methodology and reasoning, but every acting
-- tool (Bash, network access, wire requests, MCP unlock) is filtered from their
-- tool lists, so nothing can be executed against a target by the platform.
ALTER TABLE tasks ADD COLUMN advise_only boolean NOT NULL DEFAULT false;
