# Document control block — reusable front matter (issue #3)

Copy this block to the **first page** of any issued report so a downloaded copy
identifies its own version, audience and review status. The ARTEX Obsidian
renderer prints these fields in section 0 automatically; fields ARTEX does not
store render as "Not recorded" — fill them in by hand before issuing.

## The block

```markdown
## Document control

| Field | Value |
|---|---|
| Document ID | ARTEX-RPT-<task>-<YYYYMMDD> |
| Engagement name | <engagement> |
| Report version / date | v1.0 — YYYY-MM-DD |
| Prepared by | <author or producing system> |
| Review status | Self-reviewed / Pending review / Reviewed |
| Intended audience | <who may read this> |
| Classification | Confidential / Internal / Public |

**Revision history**

| Version | Date (UTC) | Change | Responsible role |
|---|---|---|---|
| v0.1 | 2026-01-01 | Initial draft (fictional example) | Author |
| v1.0 | 2026-01-05 | First issued revision; supersedes v0.1 | Reviewer |

_This is revision v1.0; earlier versions are superseded._
```

## Rules

- **Review status is explicit**: distinguish *self-reviewed*, *pending review*
  and *reviewed*. Do not require an external reviewer, and never imply approval
  when none occurred.
- **Revision table**: one row per issued version with version, date, change
  summary and responsible role. Include a superseded draft row so readers can
  identify the current copy; state which revision is current.
- **Distribution lists and private contact details stay out of this block** —
  they belong in the private engagement record, not in a template that may be
  copied into public documents.
- A classification label (e.g. "Confidential") does **not** restrict access by
  itself; access control comes from the storage and sharing channel. See
  [PUBLICATION-CHECKLIST.md](PUBLICATION-CHECKLIST.md) before widening the
  audience.
- Tables must render in GitHub Markdown and stay understandable when read
  outside the repository (no repository-relative links inside the block).
