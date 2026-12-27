# Flags — HackTheBox Takeoff, 10.129.10.96, 2026-12-27

Both flags were captured live on the running instance by ARTEX (authorized lab)
and proved end-to-end (goal proofs #895/#896 closed). Flags **rotate per
instance** — these values are valid only for the 10.129.10.96 instance engaged
2026-12-27 (the earlier instance at 10.129.250.248 produced different values:
user `0074d6babd463835f309036e3b896efd`, root `dfc867253dec0f8d6c0315bac7a312a1`
— dead after its restart).

## User flag — read via the n8n container-root bind mount

```
7bd129aa04701e9af8b0e5626e39136c
```

Read as container root (`uid 0`) through the n8n Execute Command workflow
(finding #25): `/root` inside the n8n container is a read-write bind of host
`/home/kpark`, so `cat /home/kpark/user.txt` returned the flag
(`user.txt 640 root:1001 33 bytes`). The file was root-owned but the container
root read it; www-data alone could not — this read required container root.

## Root flag — read via the SUID-root bash as kpark

```
22951ce1827c90be6fe2373a55b33754
```

Captured after the bind-mount SUID planting (finding #26): the container root
copied the host's own `/bin/bash` into `/home/kpark/sb` and made it
`root:root 4755`; SSH as kpark (key planted through the same mount) ran
`/home/kpark/sb -p -c "id; cat /root/root.txt"` → `uid=1001(kpark) … euid=0(root)`
→ root flag verbatim (`root.txt -rw-r----- 1 root root 33`).
