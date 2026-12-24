# kali-master-skill → ARTEX extraction plan

Source: `devvsquad/kali-master-skill` (all branches audited 2026-12-24) plus the
3 open `devvsquad/ARTEX` issues (#1–#3). This is the implementation plan; each
item names the source path, the ARTEX landing spot, and the effort.

## What the source repo actually contains

| Asset | Where | Size |
|---|---|---|
| Skill bundle | `kali-master/` on `recovery/v2.2-lean` | SKILL.md (tool selection, authorization gate, env awareness) · 97 technique cards · 4 workflows (single-target killchain, pentest-engagement, CTF, vuln-assessment) · 14 reference chapters · 2 exploits |
| Method corpus | `reports/METHODOLOGY.md`, `REPORT-TEMPLATE.md`, 12 engagement reports | phase rules with failure patterns, verdict vocabulary, quality gates |
| Exemplars | `walkthroughs/` | 43 HTB box walkthroughs + INDEX (exemplar channel: injected on stuck signals only) |
| Harness | `lab/` (agent.py + herdr lanes), `artex-imp` branch ports ARTEX Tier 1–3 back: knowledge packs, egress-guard, mitm addon, evidence store, seclists | multi-agent lane topology in `docs/MULTI-AGENT.md` |
| Build pipeline | `build/` | technique-coverage.json (90 cards, 11 queued) · CVE catalog sync · kev_check + kev.json · technique-drafts (accepted + `.rejected.md` with rationale) |
| Plans already written | `docs/` | ROADMAP.md (prioritized queue) · technique-gap-matrix.md (oracle-gated diff vs HackTricks/PaTT/LOLBAS) · ABT-ENRICHMENT-PLAN.md (lane→skill mapping) · RESEARCH-2026-12.md · HTB-RUNBOOK.md |
| Branch deltas | `dev`/`multi-agent` = +23 technique cards, lane docs · `abt-security` = build pipeline + CVE drafts · `artex-imp` = knowledge packs + harness ports · `data/refresh-2026-12` = data-only refresh |

## Lane A — Knowledge grounding (do first)

| # | Item | Source | ARTEX landing | Effort |
|---|---|---|---|---|
| A1 | Bake ATT&CK / WSTG / CWE knowledge packs into the Kali worker image; expose `knowledge_lookup` (technique ID / WSTG ID / CWE ID / free text) as a worker tool | `artex-imp`: `build/knowledge_fetch.py`, `kali-master/scripts/knowledge_lookup.py` | worker image build + `agent/` tool | M |
| A2 | Feed KEV + CVE catalog into `agent/cve_lookup.go` so report section 5 gets real CISA-KEV/EPSS priority instead of "Not recorded" | `build/kev_check.py`, `build/data/kev.json`, `build/sync_cve_catalog.py` | `agent/cve_lookup.go` + image build step | M |
| A3 | Map the 90-card `technique-coverage.json` into ARTEX's coverage ledger so "not assessed" lists in the report are card-grounded | `build/technique-coverage.json`, `docs/technique-gap-matrix.md` | `db/coverage_*`, `report/obsidian.go` | M |

## Lane B — Worker skill corpus (curate the delta, don't duplicate)

ARTEX already imports 79 encyclopedic `offensive-*` skills. kali-master cards are
different: step-by-step playbooks with stop criteria. Ship the delta only.

| # | Item | Source | Effort |
|---|---|---|---|
| B1 | The gap-matrix NEW-CARD queue: `database-lateral` (shipped upstream), `lfi-rfi` (shipped), `403-bypass`, `php-disable-functions`, `account-takeover`, `linux-restrictions-bypass`, `reverse-proxy-misconfig`, binary-exploitation thin card, `subdomain-takeover`, `websockets` | `docs/technique-gap-matrix.md` | M |
| B2 | ROADMAP queue: ADCS depth (ESC9/10/15, certipy shadow-creds), Entra/AWS attack paths, VPN-client exploitation (NachoVPN), 2025-26 edge CVE wave (ToolShell chain, Ivanti, PAN-OS, FortiOS), SAML/OIDC card | `docs/ROADMAP.md` §1–6 | M |
| B3 | MERGE list: LOLBAS table into windows-privesc, DNS-rebinding into ssrf-exfil, API-key-leaks into mobile, management-interface default creds into internal-recon | `docs/technique-gap-matrix.md` MERGE | S |
| B4 | The 11 `queued_cards` from `technique-coverage.json` | `build/technique-coverage.json` | S |
| B5 | License discipline: AGPL sources (red-run) = adapt + attribute; no-license sources (ToolShell notes) = rewrite + attribute — carry attribution headers | `docs/ROADMAP.md` | S |

## Lane C — Planner and orchestration method rules

| # | Item | Source | ARTEX landing | Effort |
|---|---|---|---|---|
| C1 | Port the method rules into planner/worker briefs: "enumeration ends when you can name the software"; CVE research before hand-crafting; phase-0 ground truth (callback IP, listeners before exploits); two-strike rule; reproduce ×2 before reporting | `reports/METHODOLOGY.md` | planner system prompt / task brief | S |
| C2 | Briefing contract: never put machine-specific intel (CVE ids, PoC names, "confirmed working") in task briefs; pause/message/outcome operator channels; never kill a container — pause | `docs/HTB-RUNBOOK.md` | task brief template + steering API conventions | S |
| C3 | Conditional lane topology with entry criteria + typed outputs + WIP=3 + stall recovery: enum / web / ad / exploit / net-pivot / crack / container / cloud / ai-surface / opsec-gate | `docs/MULTI-AGENT.md`, `docs/ABT-ENRICHMENT-PLAN.md` | worker orchestration (ARTEX already has multi-worker + stagnation detection; add lane brief templates) | L |
| C4 | Walkthrough exemplar channel: inject a relevant walkthrough ONLY on stuck signals (prep-loop nudge), never from reports/, never on general activity match | `artex-imp` log, `walkthroughs/` | stagnation hook → governed exemplar injection | M |

## Lane D — Harness patterns

| # | Item | Source | ARTEX landing | Effort |
|---|---|---|---|---|
| D1 | Seclists/wordlist manifest baked into the worker image (deterministic fetch + MANIFEST) | `artex-imp`: `lab/wordlists/MANIFEST.md`, `fetch-seclists.sh` | worker Dockerfile | S |
| D2 | Harness regression bench: replay recorded engagement scenarios against new images | `build/replay_bench.py`, `lab/test_harness_new.py` | extend `scripts/test_xbow_bench.py` / CI | M |
| D3 | Evidence-store parity check: compare `lab/store.py` (artex-imp) against `evidence/store.go`; adopt anything missing (export verification, redaction pass) | `artex-imp:lab/store.py` | `evidence/` | S |

Skip: `egress-guard.sh`, `mitm_addon.py`, `stateful_guard` equivalents — ARTEX's
`intercept/` + `egress/` already implement these (the artex-imp branch ports them
FROM ARTEX, not to it).

## Lane E — Report pipeline (includes the 3 open issues)

| # | Item | Source | ARTEX landing | Effort |
|---|---|---|---|---|
| E1 | Issue #3: reusable document-control block (doc ID, version, review status self/pending/completed, audience, classification, revision table) + optional renderer fields that print "Not recorded" when absent | `devvsquad/ARTEX` issue #3, `reports/REPORT-TEMPLATE.md` §0 | `reports/` docs + `report/obsidian.go` | S |
| E2 | Issue #1: publication checklist (synthetic-by-default public copies; verify the exported file; black rectangles don't remove text; synthetic-marker demonstration) | issue #1 | `reports/PUBLICATION-CHECKLIST.md` + README link | S |
| E3 | Issue #2: one-page editorial checklist (conclusion/limitation/decision identifiable; assessment vs methodology; unknown vs not-assessed) + AI-disclosure prompt | issue #2 | `reports/EDITORIAL-CHECKLIST.md` + README link | S |
| E4 | Generate the "not assessed" section from the rejected-findings ledger (rule: findings with status ≠ exploited render as potential/blocked, never confirmed) | `docs/ROADMAP.md` §1 | `report/obsidian.go` + `db/rejected_findings.go` | M |
| E5 | Per-asset retest status in the Obsidian template | `docs/ROADMAP.md` §1 leftover | `db/finding_retests.go` → renderer | S |

## Lane F — Data refresh ops

| # | Item | Source | Effort |
|---|---|---|---|
| F1 | Scheduled CVE/KEV/knowledge-pack refresh in the worker image build (versioned, deterministic, manifest) | `data/refresh-2026-12` branch pattern, `build/sync_cve_catalog.py` | S |

## Order of execution

1. **E1–E3** (the 3 issues — small, unblock report process; #1 also mitigates the
   live lab credentials currently in the pushed REPORT.md).
2. **A1–A2** (knowledge packs + KEV → closes the biggest honesty gap in reports).
3. **C1–C2** (method rules into briefs — cheap, immediately improves runs).
4. **B1–B4** (skill delta, license-attributed).
5. **A3 + E4–E5** (coverage-grounded "not assessed", retest rendering).
6. **C3–C4, D1–D3, F1** (orchestration lanes, exemplar channel, harness polish).

## Risks / notes

- License hygiene is mandatory for B-lane items (AGPL/no-license sources).
- Card→ARTEX-skill conversion must not duplicate the 79 imported encyclopedias:
  playbooks with stop criteria only.
- The walkthrough exemplar channel (C4) must stay governed (stuck-signals only)
  or it turns into answer-leaking.
- Data packs (A1/F1) are pinned by version/commit — deterministic rebuilds only.
