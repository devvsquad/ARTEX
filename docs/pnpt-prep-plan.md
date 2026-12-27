# ARTEX → PNPT exam support plan

Goal: turn ARTEX into the training platform, knowledge base, and report
machinery for the TCM Security **PNPT** certification — without breaking the
exam's rules.

## 1. What the PNPT actually requires

- **5 exam days**: external penetration test → pivot into an internal Active
  Directory network → escalate to Domain Admin and prove it (DCSync).
- **+2 days**: a full professional penetration-test report.
- **Debrief**: live call defending the engagement with a TCM assessor.
- No flags: the deliverables are the compromise chain **and the report**.

## 2. The compliance frame (TCM AI policy, verified 2026-12-26)

From [TCM's AI tools policy](https://tcm-sec.com/ai-tools-and-certification-exams/):
AI tools **are allowed during the exam** provided (a) use is **disclosed in the
report** — where, why, how; (b) the work still demonstrates **your own
understanding and judgment**; (c) **no human assistance**. AI must not generate
answers or replace your technical understanding.

So the line is:

| Use | Verdict |
|---|---|
| ARTEX runs your home lab while you train (pre-exam) | ✅ unrestricted — it's practice |
| ARTEX drafts/edits/formats the exam report, you verify every claim | ✅ allowed, disclose it |
| ARTEX as an **advise-only** assistant during the exam (suggests the next command, explains output) | ✅ allowed, disclose it — you run everything and understand every step |
| ARTEX autonomously exploits the exam environment for you | ❌ that is "AI generating your answers" — it fails the policy and the debrief |
| Any human help | ❌ unchanged ban |

## 3. The three-tier setup

### Tier 1 — Training platform (now, unrestricted)

- Build the PNPT-style home lab (TCM's course lab, or an AD forest: DC + members
  + Kali). Connect it to the ARTEX sandbox over a LAN bridge instead of the HTB
  VPN (per-task egress scope pins the lab IPs).
- Run full autonomous engagements exactly like the FailStation one: goal-mode
  tasks, the imported offensive-* skills, kali-master methodology, findings with
  evidence. Every run ends in `reports/` + a `walkthroughs/` entry — the
  FailStation pair is the template.
- Focus machines on the PNPT-specific chain the FailStation run did NOT touch:
  **external → initial AD foothold → Kerberoasting/AS-REP → BloodHound paths →
  ADCS → DCSync**. The imported cards (`offensive-active-directory`,
  `offensive-kerberos-modern-attacks`, `offensive-adcs-*`, `netexec`,
  `impacket`) plus kali-master's AD cards cover the technique space.

### Tier 2 — Report machinery (now)

- The exam report uses the same pipeline as `reports/`:
  `GET /api/report?task=N&template=obsidian` (sections 0–11, appendices A–F,
  honest "Not recorded"), plus the **editorial checklist** and the
  **AI-disclosure prompt** from `reports/EDITORIAL-CHECKLIST.md`.
- The disclosure text maps 1:1 to TCM's example format: tool, where in the
  process, why, how, and what you personally reviewed.
- The debrief: `walkthroughs/` entries are the training wheels for defending a
  chain live — practice presenting one before exam day.

### Tier 3 — Exam mode (exam week, disclosed)

- Use the **`pnpt-advisor` skill** (already on `devvsquad/ARTEX` main,
  `skills/pnpt-advisor/`): advise-only hard gates — it outputs the exact
  command, why, what to look for, and the next decision point; **you run
  everything on your own Kali**; it never executes against the exam scope.
- ARTEX still serves as the notes/evidence hub: paste command output, it keeps
  the timeline, flags what matters, and reminds on screenshot discipline.
- The final report is written from your notes with ARTEX-assisted drafting —
  with the disclosure section completed by you (what tool, where, why, how,
  what you personally verified).

## 4. Gaps to close (queued on `pnpt`)

1. **Merge `pnpt-advisor` into this branch** (it exists only on the fork's
   `main` today) and extend its references for the PNPT's AD chain
   (Responder/mitm6 → relay → Kerberoast → ADCS → DCSync decision tree).
2. **AD home-lab lane**: the sandbox egress config for a LAN-bridged lab
   (same operator-scope mechanism proven on FailStation).
3. **Report-mode tuning**: a PNPT-specific section template variant
   (scope/credentials, attack narrative, remediation the TCM rubric expects).
4. **Debrief practice**: a command that replays a finished engagement's
   `AGENT-TRACE.md` as flashcards ("why this step?", "what did the output mean?").
