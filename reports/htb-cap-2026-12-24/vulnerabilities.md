# Vulnerability explanations — HackTheBox lab 10.129.8.141 (`cap`), 2026-12-24

Three vulnerabilities were confirmed and registered during the ARTEX engagement
(findings 2, 3, 4 in the standalone findings table; exploration nodes 232, 242,
254). Together they form one unauthenticated-to-root chain. Full evidence-bound
detail lives in [REPORT.md](REPORT.md) sections 6–7; this file is the
plain-English explanation plus the patch guidance.

All commands below were executed by the ARTEX worker against the authorized
lab target only.

---

## V1 — Unauthenticated IDOR on `/data/<id>` and `/download/<id>` (CRITICAL)

**Class**: broken access control / insecure direct object reference (CWE-639).
**Component**: "Security Dashboard" web app (Flask behind gunicorn), 10.129.8.141:80.

### What it is

The app gives every client a packet-capture "snapshot" identified by a numeric
id (`/capture` assigned the anonymous probe `Location: /data/1`). Both
`/data/<id>` (HTML view) and `/download/<id>` (raw PCAP) look the object up by
id alone:

- `GET /data/2` … `/data/10` → 302 redirect to `/` (denied — an authz hook exists),
- `GET /data/0` → **200, 17147 bytes** — a different user's (admin's) snapshot,
- `GET /download/0` → **200, 9935-byte PCAP** (`application/vnd.tcpdump.pcap`).

So the authorization check exists but permits id 0 (and the caller's own
assigned id) to anyone, including unauthenticated requests. The id alone
decides whose capture is returned.

### Why it matters

The admin snapshot's PCAP contains a **cleartext FTP session**
(`USER nathan` / `PASS …`), and those credentials validate on the host's FTP
service — this single gap hands an anonymous visitor working credentials. It
was the machine's entry vulnerability. Every user's captures (and anything
their traffic contains) are equally exposed; only ids 0–10 were tested, so the
full id space is unverified.

### Chain evidence (measured)

- id sweep unauthenticated: 2 of 11 ids (0, 1) → 200; 9 → 302.
- `/download/0` → 9935-byte PCAP; `tshark` inside it: `USER nathan / PASS …`.
- FTP login with those creds → 226, lists `user.txt` (33 bytes); anonymous FTP refused (530).

### How to patch

Lasting fix (Flask routes `/data/<int:id>`, `/download/<int:id>`):

1. Require an authenticated session on both routes — an anonymous request must
   never resolve **any** id, including 0.
2. Authorize by ownership server-side: resolve the snapshot's owner and return
   403/404 when it is not the caller. Never trust the id as the authorization
   decision.
3. Defense in depth: stop exposing sequential per-user ids — return the
   caller's snapshot from `/capture` via an opaque per-session handle (UUID) so
   objects are not enumerable at all.
4. Add regression tests: anonymous request to every `/data/N`, authenticated
   cross-user request → both must fail.

Temporary mitigation: block/gate `/data/` and `/download/` at the reverse
proxy until the fix ships.

**Independent of the web fix**: the FTP credential exposed in the PCAP is
burned — rotate it, and review the exposed capture for other secrets.

---

## V2 — Reused nathan credentials grant SSH login (HIGH)

**Class**: credential reuse (CWE-521 via cleartext-protocol exposure).
**Component**: OpenSSH 8.2p1 Ubuntu-4ubuntu0.2, 10.129.8.141:22, account `nathan` (uid 1001).

### What it is

The password leaked in cleartext over FTP inside the admin PCAP (V1) is the
**same password** SSH accepts for `nathan`. Login succeeded on the first
attempt with public-key auth disabled and only password auth allowed:

```
sshpass -p '<redacted>' ssh -o PubkeyAuthentication=no \
  -o PreferredAuthentications=password \
  -o ProxyCommand="nc -X 5 -x <egress-proxy> %h %p" \
  nathan@10.129.8.141 'id; hostname; cat /home/nathan/user.txt'
→ uid=1001(nathan) gid=1001(nathan) groups=1001(nathan)
→ hostname: cap
→ user.txt: c316a75ace65bb31d7967cc5385c3816
```

The attribution controls (`PubkeyAuthentication=no`,
`PreferredAuthentications=password`) prove the reused password alone opened the
shell — a read-only FTP credential leak became interactive command execution.

### Why it matters

SSH turns a file-read into a user shell: process execution, local enumeration,
and the stepping stone to V3. Bounded impact recorded: `sudo` denied for
nathan ("Sorry, user nathan may not run sudo on cap."), no user crontab — this
credential alone stops at user level.

### How to patch

1. **Rotate** `nathan`'s password immediately (it traversed the network in
   cleartext and sat inside an anonymously downloadable capture).
2. Disable SSH password authentication: `PasswordAuthentication no` (and
   `KbdInteractiveAuthentication no`) in `sshd_config`; provision per-user
   keys.
3. Audit **all accounts** for reuse of the same secret across FTP/SSH/other
   services — only `nathan` was tested; reuse elsewhere is untested, not
   absent.
4. Replace cleartext FTP with SFTP/FTPS so future captures contain no reusable
   secrets, and purge the exposed capture from the dashboard's data store.

---

## V3 — `cap_setuid` file capability on `/usr/bin/python3.8` (HIGH)

**Class**: Linux capabilities misconfiguration (CWE-250), GTFOBins `cap_setuid`.
**Component**: `/usr/bin/python3.8`, 10.129.8.141 (`cap`, Ubuntu 20.04, kernel 5.4.0-80-generic).

### What it is

`getcap -r /` (as nathan) found exactly one `cap_setuid` carrier on the
filesystem:

```
/usr/bin/python3.8 = cap_setuid,cap_net_bind_service+eip
```

Because `cap_setuid` sits in the binary's **effective** set, any local user can
ask that interpreter to change its own UID to 0 — no sudo, no cron, no kernel
exploit:

```
/usr/bin/python3.8 -c 'import os; os.setuid(0); os.system("/bin/sh")'
```

Executed live **2 of 2 sessions** (one-shot + interactive PTY): both printed
`uid=0(root) gid=1001(nathan)`, listed `/root` (`drwx------ root:root`), and
read the root flag `3aa528052739d2a79539791b1528c9eb`. All post-escalation
actions were kept read-only.

The other capability-bearing files found (`/usr/bin/ping`,
`/usr/bin/traceroute6.iputils`, `/usr/bin/mtr-packet`, `gst-ptp-helper`) carry
only `cap_net_raw`/`cap_net_admin`/`cap_net_bind_service` and are benign.

### Why it matters

Any code execution as **any** local user is immediately root — the exposure is
structural (the capability applies to every caller), confirmed for nathan. It
was the last step of the unauthenticated-to-root chain V1 → V2 → V3.

### How to patch

1. Remove the capability from the interpreter:
   `setcap -r /usr/bin/python3.8`. A general-purpose interpreter must never
   carry `cap_setuid` in its effective set.
2. If something genuinely needs to bind low ports as non-root, prefer either
   `sysctl net.ipv4.ip_unprivileged_port_start=0` (or the systemd equivalent)
   or `cap_net_bind_service` on a **dedicated minimal helper** — never on an
   interpreter that can execute arbitrary code.
3. Add a configuration check to the build/pipeline: fail on any file where
   `getcap` output includes `cap_setuid`, `cap_dac_override`, `cap_sys_admin`
   (etc.) on interpreters/shells; schedule a recurring `getcap -r /` audit.
4. Rotate credentials/root-adjacent data on the assumption the box was rooted
   (flag files aside, treat all local secrets as exposed).

---

## Chain summary

```
anonymous HTTP  ──►  GET /download/0 (V1, IDOR)  ──►  admin PCAP with FTP USER/PASS
                        │
                        ▼
             FTP validation + password reuse (V2) ──►  SSH login as nathan → user.txt
                        │
                        ▼
             getcap -r / → /usr/bin/python3.8 cap_setuid (V3) ──►  uid=0 → root.txt
```

Fixing V1 alone breaks the remote chain at its first link; V2 and V3 must still
be patched because both leave the host one leaked credential / one local
account away from root on their own.
