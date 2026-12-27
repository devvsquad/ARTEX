# Privilege escalation (Windows & Linux)

Use when you have a shell on a box but need SYSTEM/root, or need to reach a user
with more rights. Advise the run, never run it yourself.

## Windows

### First moves on any Windows shell

```cmd
whoami /all & ipconfig /all & net user & net localgroup administrators
systeminfo | findstr /B /C:"OS Name" /C:"OS Version"
```

- **Why:** identity, groups, OS (→ missing-patch kernel privesc), and who else is on
  the box. Screenshot it all.

### Automated enumeration (run the checklist, not the tool blindly)

```cmd
winPEASany.exe        (download: https://github.com/peass-ng/PEASS-ng releases)
powershell -ep bypass -c "Import-Module .\PowerUp.ps1; Invoke-AllChecks"
```

- **What to look for:** unquoted service paths + weak permissions on the binary
  (`sc qc`, `accesschk`), services running as SYSTEM whose binary you can rewrite,
  AlwaysInstallElevated, stored creds (`cmdkey /list`, unattended.xml, sysprep,
  registry autologon: `reg query "HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon"`),
  scheduled tasks you can influence, SeImpersonate/SeBackup privilege tokens.
- **Decision:** found SeImpersonate + SMB/service available → PrintSpoofer /
  RoguePotato style. Found weak service → rewrite/restart. Found stored creds →
  try them with netexec across the subnet (likely a reuse win).

### Token abuse quick reference

| You have | Route |
|---|---|
| SeImpersonate | PrintSpoofer / JuicyPotato variants |
| SeBackupPrivilege | robocopy /restore → SAM/SYSTEM or NTDS.dit copy |
| SeAssignPrimaryToken/SeDebug | potato family / process injection |

## Linux

```bash
id; uname -a; sudo -l; cat /etc/crontab; ls -la /etc/cron* 2>/dev/null
find / -perm -4000 -type f 2>/dev/null        # SUID
getcap -r / 2>/dev/null                       # capabilities
ls -la /home /tmp /var/tmp                    # other users' leftovers
cat /etc/passwd | grep -v nologin; netstat -tlnp 2>/dev/null
```

- **Look for:** `sudo -l` entries (GTFOBins), SUID binaries (GTFOBins), writable
  cron scripts called by root, credentials in config files
  (`grep -ri pass /home 2>/dev/null`), ssh keys, internal-only listening services
  (pivot candidates — [pivoting.md](pivoting.md)).
- **Automated:** linPEAS or LinEnum; Linux Exploit Suggester against `uname -a`.

## Rule of thumb for the exam

Prefer the **credential-reuse** route over a technical exploit: any new cred/hash
goes straight into `netexec smb SUBNET -u USER -p PASS --continue-on-success` —
admin on another box (or on the DC) usually ends the chain faster than a kernel
bug, and it screenshots better.
