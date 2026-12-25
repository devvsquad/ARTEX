# Editorial checklist — the final plain-language pass

One page, run by the author before any report is issued. Not another technical
template: it checks whether a **reader** can follow the document.

## 1. The non-specialist test

A reader who skips every appendix should still be able to answer, from the
executive summary alone:

- [ ] What is the **main conclusion**?
- [ ] **Why it matters** (in the reader's terms, not the tool's)?
- [ ] What is the **main limitation** of that conclusion?
- [ ] What **decision** is requested from the reader?

## 2. Assessment vs methodology

Keep the two separate and labelled:

- [ ] **Assessment** = what the author concludes (e.g. "the credential exposure
      is exploitable and was exploited").
- [ ] **Methodology** = the basis and the limits of that conclusion (what was
      tested, from where, how many attempts, what was out of scope).
- [ ] Every claim is one of: **observation** (recorded output), **inference**
      (labelled as such), **unknown** (we could not determine), or **not
      assessed** (never tested). "Unknown" and "not assessed" are different
      statements and must not be merged.

Fictional example: "The login endpoint accepts 5 attempts/minute (observation);
we infer rate limiting exists but could not confirm its scope (inference);
internal APIs were not assessed."

## 3. Mechanics

- [ ] Headings match content and nest sensibly.
- [ ] Every figure/table has a caption that survives being read alone.
- [ ] Acronyms are expanded on first use; terminology is consistent throughout
      (pick one of "worker"/"agent", "finding"/"vulnerability" and keep it).
- [ ] References/links resolve.

## 4. AI disclosure (author-completed)

Complete this honestly per document. Do not prefill it, and do not assume the
AI use was editorial-only.

- **Tool(s) used**: …
- **Where in the process**: …
- **Why it was used**: …
- **How it was used** (generated / translated / summarised / tested / wrote):
  …
- **What the author personally reviewed and verified** (and how): …

Relevant policies: [TCM Security — AI tools and certification
exams](https://tcm-sec.com/ai-tools-and-certification-exams/) ·
[PNPT certification](https://certifications.tcm-sec.com/pnpt/).

## 5. Separation

- [ ] Editorial recommendations from reviewers are clearly separated from the
      report's actual findings and requirements — a suggestion is not a
      requirement and must not be presented as one.

Documentation only. Keep real submissions and client material out of examples.
