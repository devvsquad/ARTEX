# Methodology and references — HackTheBox lab 10.129.8.141 (`cap`), 2026-12-24

The engagement was executed end-to-end by **ARTEX** (autonomous agent + planner
+ worker sandboxes behind an egress guard): goal-driven planning, live
exploitation through the recording proxy, evidence-bound finding registration,
and an honest coverage ledger. The human layer of this folder
([vulnerabilities.md](vulnerabilities.md),
[commands-and-tools.md](commands-and-tools.md), [flags.md](flags.md)) was
distilled afterwards from the stored finding reports and the activity log.

## Report architecture

The report follows the template mandated by the
[`kali-master-skill`](https://github.com/BaaRai) repo:

- Template: `kali-master-skill/reports/REPORT-TEMPLATE.md` — sections 0–11
  (document control → executive summary → scope/ROE → methodology → attack
  narrative → CVE register → findings summary → findings detail →
  recommendations → appendices A–F → completion checklist), evidence-bound,
  English-only, no fabricated CVE/CVSS/output.
- Report produced by the new ARTEX renderer
  `GET /api/report?task=3&template=obsidian` (`report/obsidian.go`, branch
  `pnpt`), which maps ARTEX data onto that template and prints **"Not
  recorded"** for every field ARTEX does not store (CVSS, CVE, EPSS/KEV, ROE,
  tool versions, cleanup) instead of inventing them — see REPORT.md's
  completion checklist for the honestly-unchecked items.

## kali-master-skill material applied

| Reference (repo path) | How it shaped this engagement |
|---|---|
| `kali-master/techniques/idor-methodology.md` | V1: enumerate the object-id space (`/capture` → own id 1), sweep ids 0–10 to map the authorization boundary, prove cross-user read with size/type differentials before claiming anything. |
| `kali-master/techniques/cred-reuse-matrix.md` | V2: "test every cred against every surface" — the FTP credential from the PCAP was immediately validated on FTP and then SSH (with `PubkeyAuthentication=no` attribution controls). |
| `kali-master/techniques/linux-privesc-flow.md` | V3: ordered local enum — quick wins first (`sudo -l`, `crontab -l` — both dead ends, recorded), then `getcap -r /` which hit `cap_setuid` on python3.8 (GTFOBins technique). |
| `kali-master/techniques/pentest-coverage-checklist.md` | Coverage honesty: `nmap -sU` unsupported → recorded as a gap; id space bounded to 0–10; canary parameter probes with zero reflections recorded as negative facts via `record_coverage`/`record_fact`. |
| `kali-master/techniques/pentest-efficiency-rules.md` | Stop-on-signal: the stagnation detector's "25 identical responses" warning pivoted the worker from repeating `/data` probes to the method matrix and vhost checks instead. |
| `kali-master/workflows/single-target.md` | Single authorized target discipline: scope = `10.129.8.141/32` (task_scope row, operator-approved); every egress route pinned to the target; Cloudflare-vhost probes forbidden from dialing real Cloudflare IPs. |
| `kali-master/reports/METHODOLOGY.md` | "Ground truth before the first packet" and evidence-per-claim habits: every finding step cites trace steps, bindings, or recorded outputs. |
| `kali-master/reports/REPORT-TEMPLATE.md` | The verdict vocabulary (confirmed/unverified/contradicted/not assessed/not applicable) used in REPORT.md section 5. |

## ARTEX-specific mechanics worth knowing

- **Egress**: the worker sandbox has no direct route; all target traffic went
  through the HTTP CONNECT/SOCKS5 guard (`artex-egress-3`). SSH had to be
  tunneled (`ProxyCommand="nc -X 5 -x …"`, then a corkscrew-style CONNECT
  script) — this environment constraint, not target behavior, is why raw
  `nmap` SYN/UDP scans were impossible.
- **Planner steering**: blocked tool calls in Appendix A tagged
  `Blocked by hook` are real-time course corrections (e.g. "finish the IDOR
  proof before FTP privesc", "do not start SSH yourself — another intent owns
  it"). They are retained verbatim because they are part of the record.
- **Evidence storage**: findings carry bound traffic bindings (HTTP) and/or
  recorded command outputs (SSH/FTP are not HTTP, hence no bindings — stated
  per finding rather than hidden).
