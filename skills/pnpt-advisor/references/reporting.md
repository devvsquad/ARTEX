# Reporting & debrief (the last 2 days)

The PNPT pass depends as much on the report and debrief as on the DC sync. AI use
**must be disclosed** (TCM policy): where, why, and how it was used.

## Structure (TCM templates / professional standard)

1. **Cover page & engagement overview** — client, scope, dates, methodology summary.
2. **Executive summary** — plain-language: what an attacker with the found path could
   do, overall risk rating. Write this LAST, keep it one page.
3. **Attack narrative** — the external → internal → DA → DC chain, step by step,
   with screenshots of every command and its output (timestamps on).
4. **Findings** — one per vulnerability/misconfiguration:
   - Title, severity (Critical/High/Medium/Low + CVSS if you like), affected hosts
   - **Proof** — the screenshot(s) and the exact command
   - **Impact** — what it enabled in the chain (e.g., "allowed cred reuse onto FS01")
   - **Remediation** — concrete fix, not "harden it"
   - **References** — CVE/MITRE links
5. **Additional items / low-risk observations** — small stuff that didn't chain.
6. **AI disclosure statement** (required, see below).
7. **Appendix** — full command output, tool versions.

## Severity & findings discipline

- Every finding must have a **reproducible proof**. If you can't screenshot it, it
  didn't happen for the grader.
- Tie each finding to the attack path: graders follow the chain you claim, hop by hop.
- Don't inflate count: 5 solid chained findings beat 15 shallow ones.

## AI disclosure statement (required by TCM policy)

Include a short section, e.g.:

> During this engagement I used an AI assistant (ARTEX pnpt-advisor, a modified
> open-source self-hosted tool) for: command syntax reference, methodology
> checklists, and report drafting assistance. All commands were executed manually
> by me; all analysis, target interaction, and findings verification were performed
> by me; all screenshots and evidence were captured by me directly.

Adapt honestly — list what it actually did. The debrief requires you to explain any
step the AI suggested as if you chose it, so while working, note *why* each step was
taken (the advisor's "why" lines are your report narrative — keep them).

## Note-taking while testing (pays off here)

- Keep a running `notes.md` per day: timestamp, command, result, screenshot filename.
- Name screenshots descriptively: `02-kerberoast-getuserspn-requests.png`.
- The advisor's attack-path "Why" lines from each answer can be pasted straight into
  the report's attack narrative.

## Debrief prep (15 minutes)

- Rehearse the chain in 5–8 hops: foothold → cred → pivot → DA → DC sync.
- Be ready to explain *why* each tool was chosen and what its output meant.
- Have your AI-use answer ready in one sentence.
