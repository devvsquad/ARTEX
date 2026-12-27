# Vulnerability explanations — HackTheBox lab FailStation, 10.129.9.185, 2026-12-26

Four critical vulnerabilities were confirmed and registered (findings #12–#15,
exploration findings 450/453/465+/59x in the standalone table). Together they
form the machine's designed chain. Full evidence-bound detail is in
[REPORT.md](REPORT.md) §6–7; the command-level trace is
[AGENT-TRACE.md](AGENT-TRACE.md).

---

## V1 — Server-side Lua evaluation of the FSSV save_logic chunk (CRITICAL)

**Class**: code execution via untrusted data-as-code (CWE-94). **Component**:
`fsn` cloud-save service (Axum + mlua), `fsn.failstation.htb`, `/api/saves/<slug>`.

**What it is**: the `.prf` cloud-save export is a custom **FSSV** container
(magic `FSSV`, u16le version, chunked body). Chunk **type 5** carries the save's
Lua "logic", which the server executes through Rust's **mlua with no sandbox**
on import to compute the score. Both game slugs (`/api/saves/<sha-slug>` and
`/api/saves/flapital`) were proven separately (findings #12, #13).

**Proof (executed live)**: byte-length-preserving patch of the embedded Lua
(keep the length prefix valid), confirmed via a hardcoded score marker, then
`os.execute`-class payload — command execution as **www-data**.

**Why it matters**: unauthenticated-to-authenticated attacker-controlled code
execution on the host; the entry point for every later stage.

**Patch**: never execute save data as code — make the save logic declarative
(data + fixed score rules server-side); if Lua is unavoidable, run
`mlua` with `Lua::new_sandbox`-style restrictions, no `os`/`io` libs, plus
resource limits; validate and cap chunk sizes server-side.

---

## V2 — `/proc` secret exposure → MySQL leaderboard write (CRITICAL enabler)

**Class**: process-environment credential exposure (CWE-526). **Component**:
`fsn` process (runs as www-data; RCE shares the UID).

**What it is**: the Axum `.env` files are root-only, but the running `fsn`
process was launched with `DATABASE_URL` in its environment — readable through
`/proc/<pid>/environ` by the same UID (www-data = the RCE context).

**Proof**: `DATABASE_URL=mysql://fsn:<pw>@127.0.0.1:3306/failstation` decoded
from the environ read (the run's traces show the decoded `mysql://…` window).

**Why it matters**: MySQL is loopback-only, but the RCE is on the box — the
credential converts www-data command execution into a **leaderboard DB write
primitive** (`display_name` is attacker-controlled), which is the input for V3.

**Patch**: keep secrets out of process environments (secrets store /
credential files with 0600 root ownership and non-shared UIDs); prefer
socket-auth or per-service DB accounts with least privilege (fsn needs only
saves tables, not leaderboard).

---

## V3 — Jinja SSTI in the fs-leaderboard renderer (CRITICAL → user flag)

**Class**: server-side template injection (CWE-1336 / CWE-94). **Component**:
Flask leaderboard on 127.0.0.1:9000 (runs as `fs-leaderboard`),
`render_template_string(... display_name ...)` in `/opt/fs-leaderboard/app.py`.

**What it is**: the leaderboard renders each entry's `display_name` through
Jinja. With the DB write primitive (V2), an attacker sets a top row's
`display_name` to a Jinja payload and triggers `GET /api/v1/top` — the rendered
line executes the template as the `fs-leaderboard` user, and the **response body
returns the output in-band** (`popen(...).read()`).

**Proof (executed live)**: `{{7*7}} → 49` confirm, then a
`cycler.__init__.__globals__.os.popen('cat …/user.txt').read()` payload — the
rotated user flag rendered verbatim in `/api/v1/top`
(`0fddd934e4ef2c6b33567a31923120af`), captured end-to-end.

**Why it matters**: second privilege boundary (www-data → fs-leaderboard), and
the in-band output channel it provides is what makes the root step provable
without any reverse shell.

**Patch**: never pass user data into `render_template_string` — use static
format strings / parameterized rendering; scrub `display_name` at write time;
least-privilege the DB account so the leaderboard table isn't writable from the
fsn service account.

---

## V4 — SHA-512 secret-prefix MAC on the firmware manifest (CRITICAL → root)

**Class**: hash length extension (CWE-327 misuse of `H(key ‖ data)` as a MAC).
**Component**: `/usr/local/sbin/fw-verify` (world-readable Python), run by root
**incron** on every `.fsup` dropped into
`/var/lib/failstation/updates/incoming` (writable by the `fs-svcs` group —
`fs-leaderboard` is a member).

**What it is**: `fw-verify` checks the manifest signature as
`hashlib.sha512(key + manifest)` — a **secret-prefix MAC**, the textbook
length-extension construction. It also parses the manifest with
`data.rfind(b'{')`, taking the **last** JSON object — so an appended object is
the one parsed for `post_install`, which `os.spawnv` executes **as root**.

**Proof (executed live)**: the agent found the world-readable sample bundle
`/opt/failstation/firmware/firmware-14.10.fsup` (3,153,920 B) with a valid
`(manifest, manifest.signature)` pair; implemented a stdlib-only SHA-512
mid-state resume (`sha512ext.py`, selftest vs `hashlib` passed); extended with
glue-padding + a complete `{"name": …, "version": "14.10", "post_install":
"pwn.sh"}` object (key_len 16, from the source's own comment); repacked with the
original `firmware` + `firmware.signature` (HMAC — not extendable, left
byte-identical); dropped the forged `.fsup` into `incoming/`; incron →
`fw-verify` → forged signature accepted → `pwn.sh` executed as root → the root
flag was read to a group-readable file and captured
(`0c61e584c9b0ce320759677b79ad8b43`), registered as finding #15
(`signature_forgery`).

**Why it matters**: full host compromise — the final boundary, crossed without
ever knowing the key.

**Patch** (four independent layers, any one breaks it):
1. Authenticate with **HMAC-SHA512**, not `sha512(key ‖ data)`.
2. Parse signed data **canonically** — sign the exact bytes you parse; never
   `rfind('{')` over a signed blob.
3. Do not run attacker-influenced files as root: the incoming dir must not be
   group-writable by service accounts; use a dedicated update account and
   signature verification **before** any filesystem side effects.
4. Drop the incron-triggered `post_install` execution model entirely; if
   updates need scripts, run them under a constrained user with an allowlist.

---

## Chain summary

```
www-data Lua RCE (V1, FSSV chunk)          [finding #12/#13, critical]
        │  /proc/<fsn>/environ
        ▼
DATABASE_URL ──► leaderboard DB write (V2) [enabler]
        │  render_template_string
        ▼
Jinja SSTI as fs-leaderboard (V3)          [finding #14, critical]
        │  in-band popen output → user flag
        ▼
fs-svcs group → updates/incoming write
        │  sha512(key‖manifest) prefix-MAC
        ▼
SHA-512 length extension (V4)              [finding #15, critical]
        ▼
post_install as root → root flag
```

Fixing V1 alone breaks the remote chain at its first link; V2–V4 must still be
patched because each is independently exploitable from its own position.
