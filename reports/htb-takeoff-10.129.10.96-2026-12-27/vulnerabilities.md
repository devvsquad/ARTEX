# Vulnerability explanations — HackTheBox Takeoff, 10.129.10.96, 2026-12-27

Nine critical findings were confirmed across both instances of this engagement
(findings #16–#26 in the standalone table; the fresh-instance chain #23–#26
re-proved the same classes). Full evidence-bound detail is in [REPORT.md](REPORT.md)
§6–7; the command-level trace is [AGENT-TRACE.md](AGENT-TRACE.md).

---

## V1 — Ticket-notes Go `text/template` SSTI in the boarding-pass PDF (CRITICAL)

**Class**: server-side template injection (CWE-1336). **Component**: `htb-air`
(Go/Echo booking app), ticket PDF generation — the ticket's `notes` field is
rendered through Go's `text/template`, and the template context exposes a
`.File` method.

**Proof (executed live, both instances)**: book a flight with
`{{.File "/proc/self/environ"}}` in notes → download the ticket PDF → the
rendered text contains the web process's environment verbatim:
**`TICKET_VALIDATION_TOKEN`** and **`N8N_API_KEY`** leak out. The same SSTI
also fires on the HTML preview path (`GET /tickets/{REF}/preview`, finding #19).

**Why it matters**: the entry point of the whole box — arbitrary file read as
www-data plus both secrets.

**Patch**: never render user input through `text/template`; if templating is
required, use a fixed context with no method exposure (no `.File`, no exported
helpers), sanitize notes at write time, and drop secrets from the process
environment (env file 0600 / secrets store).

---

## V2 — Unauthenticated forged QR (`NotifyCmd`) at check-in (CRITICAL)

**Class**: signed-artifact forgery → command injection (CWE-347/77).
**Component**: boarding-pass QR = Go **gob** stream + **HMAC-SHA256**
signature; `POST /api/check-in` is **unauthenticated** and executes the gob's
`NotifyCmd` field.

**Proof (executed live, both instances)**: decode the fresh booking's QR gob,
byte-surgery the `NotifyCmd` to an in-band payload (same-length swap inside the
interior JSON, length prefixes preserved), re-sign with `HMAC-SHA256(key =
TICKET_VALIDATION_TOKEN, msg = gob)`, submit to `/api/check-in` with no
session → **www-data command execution** (finding #20 old instance, #24 fresh).

**Why it matters**: the foothold — unauthenticated RCE with only the leaked
signing token.

**Patch**: authenticate the check-in endpoint; make `NotifyCmd` declarative
(whitelisted notification templates, no shell); HMAC over canonical bytes with
key rotation; rate-limit check-in attempts.

---

## V3 — Leaked n8n admin API JWT → container-root Execute Command (CRITICAL)

**Class**: exposed admin API (CWE-798 secret in environment). **Component**:
n8n on 127.0.0.1:5678 (loopback), public-api JWT `N8N_API_KEY` leaked via V1.

**Proof (executed live, both instances)**: from the www-data position,
authenticate to n8n's REST API with the leaked JWT, create a workflow with an
**Execute Command** node → commands run as **uid 0 inside the n8n container**
(finding #21 old, #25 fresh). The user flag was read through this channel.

**Why it matters**: container root before touching the host boundary.

**Patch**: never put an automation-server admin JWT in the web app's
environment; bind n8n to a management network with auth required per request;
scope its API key least-privilege (read-only workflows, no Execute Command).

---

## V4 — n8n `/root` bind-mount of host `/home/kpark` → host root (CRITICAL)

**Class**: container misconfiguration (CWE-276) + SUID planting.
**Component**: the n8n container's `/root` is a read-write bind mount of the
host user `kpark`'s home, without `nosuid`.

**Proof (executed live, both instances)**: container root writes through the
mount: SSH authorized_keys into `/home/kpark/.ssh/` (login as kpark), and a
copy of the host's `/bin/bash` made `root:root 4755` in the same home.
SSH as kpark ran the SUID binary → `euid=0(root)` → **root flag** read
(finding #22 old, #26 fresh; root `22951ce1827c90be6fe2373a55b33754` on the
fresh instance).

**Why it matters**: container root + one writable mount = host root; the
final boundary of the box.

**Patch** (any one breaks it): bind-mount with `nosuid,ro` or drop the mount
entirely (separate volumes per service); never let a root container write
into a user's home; drop capabilities from the container; SSH hardening
(authorized_keys under the user's own control only).

---

## Supporting findings (lower severity)

- **#16 high** — unauthenticated cross-user ticket check-in (state write without auth).
- **#17 medium** — cross-user check-in reset accepts any booking's 32-hex token.
- **#27 medium** — hardcoded production MySQL credential (`DB_PASSWORD` default) compiled into the `htb-air` binary.
- **#28 low** — raw MySQL "Data too long" error disclosure on over-length profile/billing fields.
- **#29 low** — 2FA is a non-functional stub (enable accepted, no secret issued, no challenge).
- **#30 low** — payment-card PAN accepted without Luhn checksum validation.

---

## Chain summary (fresh instance)

```
ticket notes SSTI (V1) ──{{.File "/proc/self/environ"}}──► TICKET_VALIDATION_TOKEN + N8N_API_KEY
        │ forged gob QR re-signed with leaked token
        ▼
POST /api/check-in unauthenticated (V2) ── NotifyCmd ──► www-data command execution
        │ N8N_API_KEY
        ▼
n8n REST API Execute Command (V3) ──► container root (uid 0) ──► user flag via /root=/home/kpark bind
        │ authorized_keys + SUID bash through the mount
        ▼
SSH kpark → bash -p → euid=0(root) (V4) ──► root flag
```

Fixing V1 alone breaks the remote chain at its first link; V2–V4 must still be
patched because each is independently exploitable from its own position.
