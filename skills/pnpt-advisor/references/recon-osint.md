# Recon & OSINT (Phase 1) + external foothold

Goal of the phase: map the external footprint, collect emails and possible
credentials, and find a way in (web app flaw, cred reuse, or exposed service).
Run everything from the Kali box. Screenshot every result worth reporting.

## Subdomain enumeration

```bash
subfinder -d TARGET_DOMAIN -all -silent > subs.txt
# why: passive subdomain enumeration from many sources, no packets to the target
amass enum -passive -d TARGET_DOMAIN -o amass.txt          # if installed; slower, deeper
cat subs.txt amass.txt 2>/dev/null | sort -u > all-subs.txt
```

- **Look for:** subdomains that look like login portals, VPN, mail (OWA), dev/test
  systems, Jenkins or other often-misconfigured services.
- **Decision:** resolve what's alive next (`httpx` below); park logins/VPN for the
  foothold phase.

`crt.sh` (certificate transparency) also enumerates subdomains:

```bash
curl -s "https://crt.sh/?q=%25.TARGET_DOMAIN&output=json" | jq -r '.[].name_value' | sort -u
# why: certs leak internal naming conventions (SANs) — useful for username formats later
```

## Alive hosts & tech fingerprint

```bash
httpx -l all-subs.txt -silent -status-code -title -tech-detect -o alive.txt
# why: which subdomains actually have a web service, and on what stack
whatweb https://TARGET_HOST   # if installed; simple fingerprint fallback
```

- **Look for:** old tech (old WordPress, exposed Jenkins, ancient Tomcat/IIS
  headers), unusual ports, default pages.

## DNS records

```bash
dig any TARGET_DOMAIN +noall +answer
dnsrecon -d TARGET_DOMAIN -t std
dig MX TARGET_DOMAIN +short   # mail provider: O365 vs on-prem Exchange matters later
```

- **Look for:** MX (mail), TXT (SPF/DMARC = phishing feasibility for the report),
  internal-looking hostnames leaked in records.

## Email harvesting (fuels username lists & spraying)

```bash
theHarvester -d TARGET_DOMAIN -b all -f harvest.txt
# or: hunter.io, or scrape LinkedIn manually for name -> username patterns
```

- **Look for:** email format (`first.last@`, `flast@`, …) — build the username wordlist
  for kerbrute/NetExec from this pattern.
- **Decision:** emails + naming convention → [ad-chain.md](ad-chain.md) user enumeration
  once internal; externally check breach data (DeHashed/HIBP) for plaintext reuse.

## OSINT quick wins to always mention

- Google dorking: `site:TARGET_DOMAIN inurl:login|admin|ftp`, `site:TARGET_DOMAIN ext:pdf`
  (metadata leaks author names → username format), exposed `.git`/backups.
- `whois TARGET_DOMAIN` — registrar, name servers (hosting vs on-prem).
- Breach lookup for harvested emails (DeHashed/HaveIBeenPwned) → cred reuse candidates.
- Nuclei on alive external hosts (targeted tags only, low rate):

```bash
nuclei -l alive.txt -duc -severity medium,high,critical -rl 10 -o nuclei-ext.txt
# why: known-CVE sweep of the external surface without flooding the client
```

- **Decision:** a validated cred or web flaw → foothold. Nothing external → the exam's
  expected path is usually web app or a client-side vector; re-check alive.txt for
  forgotten panels before concluding.

## External foothold

Once something looks exploitable (upload form, login, exposed service):

1. Get a shell or a session with **minimum noise** — the exam is pass/fail on the DC,
   not on volume.
2. Immediately: `whoami`, `ipconfig`, screenshot. Note the box's IP/subnet — it
   defines your first internal pivot position.
3. Web shells (if that's the vector): keep it small, don't damage the app.
4. Screenshot before and after each step — the report's attack path is built from these.

**Decision:** foothold obtained → [privesc.md](privesc.md) on that box (or go straight
to internal recon from it), and switch to [ad-chain.md](ad-chain.md) once you have any
domain position.
