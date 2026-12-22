# Tool map: what's where (ARTEX image vs Kali box)

Two runtimes matter:

- **Kali box (the human's shell)** — where every command is actually run under this
  skill. It has the full PNPT toolchain (Responder, NetExec, impacket, BloodHound,
  evil-winrm, hashcat, …) available via `apt`/pipx if not preinstalled.
- **ARTEX image** (`/usr/local/bin`, `/opt`) — referenced for syntax accuracy only
  under this skill. If ARTEX is deployed as a platform later, these are the tools
  its workers can execute.

## In the ARTEX image (verified from its Dockerfile)

| Tool | Purpose | Notes |
|---|---|---|
| nmap | scanning | wrapped as `artex-nmap` in worker context |
| nuclei (v3.11.1) | template scans | templates baked at `/opt/nuclei-templates`, pass `-duc` |
| httpx (v1.12.0) | alive/tech detection | |
| katana (v1.8.0) | crawling | |
| ffuf | content fuzzing | wordlists at `/opt/wordlists` (`common.txt`, `api.txt`, `subdomains.txt`, `params.txt`); bigger sets via `wordlists/fetch-seclists.sh` |
| dalfox, sqlmap | XSS, SQLi | |
| impacket (`python3-impacket`) | AD toolkit | **apt version** — scripts live in dist-packages, e.g. `python3 -m impacket.examples.secretsdump` or use Kali's `impacket-*` symlinks instead |
| hashcat, john, hydra, ncrack | cracking | |
| bbot (v3.0.2) | recursive recon | venv `/opt/bbot` |
| subfinder | passive subdomains | |
| whois, dig/dnsutils, netcat, sshpass, openssh-client | basics | |
| ripgrep, curl, jq, python3 | scripting | |

## NOT in the ARTEX image → advise as "run on your Kali box"

Responder, mitm6, NetExec (nxc), BloodHound/bloodhound-python, evil-winrm, kerbrute,
certipy, smbmap, enum4linux-ng, ldapdomaindump, chisel, socat, proxychains,
sublist3r, amass, theHarvester, whatweb, Metasploit, PowerSploit/PowerView,
Mimikatz/Rubeus (on-target binaries), winPEAS/linPEAS (download from
peass-ng releases), CredMaster, Burp Suite.

On Kali these are one command away if missing:

```bash
sudo apt install -y responder netexec bloodhound evil-winrm chisel proxychains
pipx install bloodhound-python certipy impacket   # or apt
```

## Version-sensitive commands (double-check before advising)

- Impacket script names differ by install (`GetUserSPNs.py` vs `impacket-GetUserSPNs`
  vs `python3 -m impacket.examples.GetUserSPNs`). When unsure, tell the human to run
  `impacket-GetUserSPNs -h` first.
- NetExec command is `netexec` (or `nxc`); CrackMapExec is its deprecated ancestor —
  same flags, different binary name.
- hashcat modes: **5600** NetNTLMv2, **1000** NTLM, **13100** Kerberoast,
  **18200** AS-REP. Verify: `hashcat --example-hashes -m 13100`.
