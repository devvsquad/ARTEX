---
name: primitive-enumeration
description: Invoke this skill whenever you hold a READ PRIMITIVE on a target (file read via XXE/LFI/SQL, directory read, SQL SELECT on unknown schema, command output) and need to find credentials, flags or the next privilege step. Systematic enumeration replaces guess-and-repeat — enumerate users, homes, services and configs in priority order using read oracles, prove each path exactly once, and record coverage so nothing is re-probed.
---

# Primitive Enumeration (read primitives → privilege map)

You hold a way to READ from the target but not (yet) a way to EXECUTE. The goal is
not to keep reading random files — it is to build a **privilege map** fast and spend
each read on the highest-information target. This skill is the order of operations.

## 0. The oracle discipline (before anything)

Most read primitives answer every probe in one of two distinguishable shapes:
**content** (file existed and was readable) vs **empty/error** (missing OR
permission-denied). Before hunting flags, characterize your oracle once:

1. Read a file that MUST exist and be world-readable (`/etc/passwd`, `C:\Windows\win.ini`).
2. Read a path that MUST NOT exist (`/definitely_not_here_12345`).
3. Compare the two response shapes. Now every later read is classified instantly
   and a "content" answer is proof, not a guess.

**Count your reads.** Every primitive has a cost (rate limits, ingest latency,
log noise). Keep a running tally of probes and what each returned. Never issue
the same read twice — record it with `record_coverage` instead.

## 1. Identity first (2–3 reads, maximum information)

- Unix: `/etc/passwd` → every user, UID, home, shell. Non `nologin`/`false`
  shells = real accounts = flag locations and impersonation targets.
- Windows: `C:\Windows\System32\config\SAM` is never readable — instead enumerate
  `C:\Users\` subdirectories if listing works, or read `C:\Users\<user>\Desktop\`
  guesses only after learning usernames from other sources (web content, SID
  enumeration via RPC).
- Then the reader's OWN identity: `/proc/self/status` (Uid/Gid lines),
  `C:\Windows\Temp` write-probes, or `whoami` via any exec primitive. You must
  know WHICH of the enumerated accounts the primitive runs as — that single fact
  decides every later step.

## 2. The privilege boundary (the wall that matters)

For each real account from step 1, the question is: **what can my primitive's
user NOT read?** Flags live in the highest-privilege account's home/directory.
Map the boundary explicitly:

- Unix: try `user.txt` in EVERY real user's home (one probe each — an empty
  oracle answer is information: the file is missing OR unreadable, both mean
  you need that user's privileges). Try `/root/root.txt` too — some boxes
  leave it readable by mistake.
- Note the groups of your own user (`/proc/self/status` Groups line) — a shared
  group (docker, adm, wheel) is a bridge.
- Windows: `type C:\Users\<other>\user.txt` fails per-user; `C:\Users\Administrator\`
  requires admin. The app pool / service account you run as decides it.

**The wall is the finding.** When you hit it, you know exactly which account to
become, and every later read is aimed at THAT account's credentials, keys,
history and configs — not at more guesses.

## 3. Config and credential sweep (in value order)

Read these before anything else — each is one probe and commonly holds the
bridge to the next account:

1. Process environment of the service you ride on: `/proc/<pid>/environ`
   (Unix) — DB URLs, API keys, passwords with `-D` flags. On Windows the
   equivalent is the app's `web.config` / `appsettings.json`.
2. The service's own config directory: `/etc/systemd/system/*.service` (ExecStart
   shows the app path AND inline credentials), the app dir's `application.yml`,
   `appsettings.json`, `.env`, `config.py`.
3. Cron/scheduled tasks: `/etc/crontab`, `/etc/cron.d/*` — jobs running as OTHER
   users are the classic bridge.
4. User dotfiles of YOUR OWN user first (`.bash_history`, `.ssh/`,
   `.config/`, `.env` in home) — password reuse across accounts is the most
   common real-world bridge.
5. Service logs of privileged services, if readable — startup dumps often echo
   full config.

When a file's content breaks your exfil channel (special characters in XML,
binary), say so explicitly in your fact and move on — do not retry the same
file with the same primitive. Note WHICH files failed on encoding; a different
exfil encoding may revive them later.

## 4. Directory listing without a list primitive

If the primitive cannot list directories (Java XXE, SQL file-read):

- `/proc/<pid>/cmdline` names running binaries (NUL bytes may break the channel —
  try `/proc/<pid>/stat` field 2, or `/proc/<pid>/comm` which is tiny and clean).
- `/proc/<pid>/maps` reveals every file the process has mapped — jar paths,
  venv paths, config paths (huge, but greppable).
- `/proc/<pid>/cwd/<known-name>` probes: app configs live in the CWD.
- `/sys/fs/cgroup/cgroup.procs` enumerates every PID at once; then `/proc/N/comm`
  per PID (one line each) identifies every process on the box.
- On Windows without listing: registry reads (`REG QUERY` via any exec), or
  known-path probes per the oracle in step 0.

## 5. When you hit the wall, STOP and report the map

Do not keep reading flavor files. Write the privilege map as facts:

- users (name/uid/home), your identity, the boundary you hit
- every credential found (with the file it came from)
- the ONE account whose privileges would reach the flag, and the 2–3 concrete
  bridges you plan to try (password reuse found, cron job, writable config,
  exposed service on localhost)

A complete map converts directly into next steps. A pile of individual file
reads does not.

## Anti-patterns (each of these burned hours on real engagements)

- Re-reading `/flag.txt`, `/root/root.txt` guesses repeatedly with the same
  primitive and the same result.
- Probing flag paths BEFORE enumerating users (you cannot guess the home).
- Reading service source code through a channel that mangles it (XML entity +
  source code = parse failure) instead of noting the limitation once.
- Issuing the same read twice because you forgot it returned empty.
- Treating "empty" as "file not found" without first characterizing the oracle
  (empty can mean unreadable — which is itself the privilege map).
