# Walkthroughs

One document per solved machine: the full path from first packet to flags,
written from the run's own evidence.

Sources:

- **Written by us** — distilled from an ARTEX engagement's stored activity,
  findings and evidence (the `reports/<engagement>/` folder is the
  evidence-bound record; the walkthrough is the readable path).
- **Imported** — community writeups, always with an attribution header naming
  the source and author (convention used by `devvsquad/kali-master-skill`
  `walkthroughs/`).

## Index

| Machine | Platform | Difficulty | Chain (one line) | Walkthrough |
|---|---|---|---|---|
| Takeoff (10.129.10.96) | HTB, Linux | Hard | notes-field SSTI → token leak → forged QR NotifyCmd (www-data) → n8n Execute Command (container root) → bind-mount SUID bash → host root | [README](htb-takeoff/README.md) |
| FailStation (10.129.9.185) | HTB, Linux | Medium | FSSV save Lua RCE → /proc DB creds → leaderboard SSTI (user flag) → SHA-512 length extension → root | [README](htb-failstation/README.md) |
| cap (10.129.8.141) | HTB, Linux | Easy | IDOR on /data/N → admin PCAP → FTP creds → SSH as nathan → cap_setuid python3.8 → root | [README](htb-cap/README.md) |

## Conventions

- One folder per machine, named for the MACHINE (the durable key — HTB IPs rotate per instance): `htb-<machine-name>/README.md`. The instance IP is recorded in the table and the report document-control block, never in the folder name.
- Start with the **chain** as a numbered list, then the per-step commands that
  actually worked, then flags and the privesc insight.
- Every command must have been executed against the machine during the run —
  no aspirational steps. Evidence lives in the linked `reports/` engagement
  folder.
- Imported walkthroughs keep their attribution header; never strip authorship.
- Machine flags and credentials appear only if the run explicitly cleared them
  for this repo (see `reports/PUBLICATION-CHECKLIST.md`).
