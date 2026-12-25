# Publication checklist — before any report leaves a private space

Run this checklist for **every copy** of an engagement report that moves to a
wider audience (public repo, GitHub issue/PR, client portal, training material).
Default posture: **synthetic examples only** in public spaces. Client originals,
exam content and private drafts stay out of public branches, issues, PRs and
attachments.

## 1. Permission

- [ ] Confirm you have permission to publish **this** content to **this**
      audience. When approval is missing or unclear, do not publish.

## 2. Start from a blank public copy

- [ ] Do not redact the working draft in place. Create a **new document** and
      include only material explicitly cleared for the target audience.
- [ ] Never commit the working draft to a public branch, even "temporarily".

## 3. Review every channel private data hides in

Check the **exported copy**, not only the source:

- [ ] Visible text (including captions, footers, code comments)
- [ ] Screenshots and images (searchable text may survive visual redaction)
- [ ] Filenames and path names inside the document
- [ ] Author/producer metadata and document properties
- [ ] Comments, tracked changes, revision history
- [ ] Embedded attachments (logs, PCAPs, archives)
- [ ] Links (may leak internal hostnames, ticket ids, tokens in URLs)

## 4. Redaction reality check

- [ ] Drawing a rectangle over text does **not** remove the underlying content:
      exported PDFs/images often keep it selectable and extractable. Delete and
      re-typeset instead.
- [ ] Verify the final file by **searching and copying its text**, not only by
      viewing it: search for credentials, hostnames, flag strings, client names,
      and any marker you know exists in the source.
- [ ] Re-run the search after every export format change (md → pdf → docx).

## 5. Demonstration (fictional data only)

Before trusting the process, prove it on a synthetic document:

- [ ] Put a unique synthetic marker (e.g. `SYNTHETIC-MARKER-7f3a`) in an
      internal comment and in a caption of the working document.
- [ ] Produce the release copy through your normal redaction flow.
- [ ] Confirm `SYNTHETIC-MARKER-7f3a` is absent from the release copy by
      text-search and copy-paste.
- [ ] Only then treat the redaction flow as verified.

## 6. Flag strings, credentials, lab data

- [ ] Machine flags (`user.txt`/`root.txt` contents) and recovered credentials
      are publication decisions, not accidents: they must be **explicitly
      cleared** for the target audience and appear only in copies marked as
      cleared, or be replaced with `<redacted>` placeholders.
- [ ] Remember the report's own classification row: a label does not restrict
      access — the publishing channel does.
