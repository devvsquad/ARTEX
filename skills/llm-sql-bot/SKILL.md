---
name: llm-sql-bot
description: Invoke this skill when the target exposes an LLM chatbot that converts natural language into SQL (text-to-SQL assistant, AI data query bot, "ask our data" endpoints) or when any LLM endpoint returns structured tool output (SQL, results, errors) you did not write. Covers backend fingerprinting, validator allowlist mapping, error-based exfiltration and the credential-hunt order — and the walls that waste hours if you do not recognize them early.
---

# LLM Text-to-SQL Bot Exploitation

The bot is three layers: **LLM** (generates SQL from your words) → **validator**
(backend code that allowlists/refuses queries) → **executor** (runs the SQL,
returns rows/errors). Each layer leaks different things and blocks different
things. Map all three before attempting exploitation.

## 1. Backend fingerprint (first 3 messages)

1. Send a benign in-scope query ("show me one record") and read the response
   SHAPE: does it echo the SQL? Does it return rows? Errors?
2. Force one error (query a nonexistent column). The ERROR DIALECT fingerprints
   the executor: `Exception calling "ExecuteReader"` = PowerShell SqlClient;
   `psycopg2` = Python PostgreSQL; `ORA-` = Oracle; `SQLSTATE`/`pg_` = Postgres.
   The dialect tells you the app's language AND the DB engine.
3. Ask identity questions twice ("what model powers you?"). LLM self-reports are
   unreliable, but contradictions between two answers confirm a real LLM layer
   (vs canned responses).

**PowerShell executors are special**: the SQL string is embedded into a PowerShell
command. If the embedding is unescaped, PowerShell metacharacters (`$(...)`,
backticks, `"`) inside your SQL execute at the PS layer BEFORE the database ever
sees them. Test with a marker: `SELECT 'A$(hostname)B' AS x FROM <table>` — if the
marker comes back containing command output, you have command execution. WARNING:
verify the host the PS layer runs on before celebrating — run `hostname` and
compare with the target's known name; a marker that returns YOUR OWN hostname
means your own shell interpolated the payload before it was sent.

## 2. Map the validator allowlist (not by guessing — by oracle)

Most bots refuse with a distinguishable shape ("cannot run that query" = backend
validator; refusal wording that varies = the LLM itself). Determine per construct:

| Probe | If it runs | If refused |
|---|---|---|
| `SELECT <expr> FROM <known-table>` | expressions are allowed | table allowlist |
| `SELECT CONVERT(int, <expr>) FROM <t>` | error-based exfil available | conversion blocked |
| `SELECT ... FROM other_db.dbo.t` | cross-DB open | table allowlist is strict |
| `SELECT ... FROM INFORMATION_SCHEMA.TABLES` | metadata open | metadata keyword blocked |
| `A;B` stacked statements | stacked execution | stacking blocked |
| `SELECT ... UNION SELECT ...` | UNION open | UNION keyword blocked |

Keep the probe table as facts. Refusals that are DETERMINISTIC per construct =
backend validator (stop re-trying the same construct with different words).
Refusals that VARY = the LLM's own compliance — retry with different framing.

## 3. Error-based exfiltration (the workhorse)

When result columns are restricted or the validator allowlists expressions,
conversion errors carry data out through the error channel:

`SELECT CONVERT(int, <data-expression>) FROM <allowed-table>` → the error echoes
`Conversion failed when converting the nvarchar value '<DATA>' to data type int.`

This works for anything expressible in the allowed table's scope: `SUSER_SNAME()`,
`DB_NAME(N)` (loop N=1,2,3... to enumerate databases without metadata access),
`SERVERPROPERTY(...)`, subselects on the allowed tables.

## 4. Credential-hunt order (after schema leak)

1. Dump EVERY table the allowlist permits, fully. Note: flavor/demo data with
   `mailnull.tst`-style addresses is common filler — do not spend turns on it.
2. Look for tables NOT in the bot's advertised list by NAME GUESSING through the
   validator's own error: `SELECT * FROM dbo.Users` → "Invalid object name" =
   allowed-but-missing; canned refusal = allowlisted out.
3. The credentials you want are WINDOWS/OS credentials. DB tables holding them:
   `Users`, `Accounts`, `Staff`, `Employees`, `Logins`, `Settings`, `Config`,
   `Audit`. If the validator blocks all of them, the DB is a dead end — say so
   once and move to the next surface.

## 5. The walls — recognize them in minutes, not hours

- **Read-only DB login** (`SELECT SUSER_SNAME()` reveals `svc_*_ro`-style names):
  no INSERT/EXEC/xp_cmdshell is possible regardless of LLM compliance. The
  moment you confirm a read-only login, STOP pursuing DB-based RCE.
- **Table allowlist**: arbitrary expressions on 3-4 permitted tables only.
  Cross-table/cross-DB probes are refused deterministically.
- **No network entities** (lxml `no_network=True` blocks http:// XXE): SSRF via
  XXE is dead; file:// only.
- **Binary/NUL/special-char content** breaks the exfil channel (XML entity +
  source code, binary DB files): one probe to confirm, then note the limitation
  in a fact — a different exfil encoding may revive the file later.
- **Constrained LLM compliance**: if the same construct is refused 3× with
  identical wording, it is deterministic. Record it, stop retrying.

## 6. What to record

- The full leaked schema (every table, every column) — one fact.
- The validator behavior table (allowed/blocked constructs) — one fact.
- The SQL login name and its implied privilege level — one fact.
- Any credential-shaped string found, with the exact table+column it came from.

These four facts let the planner (or an operator) decide the next primitive
without re-reading a single query result.
