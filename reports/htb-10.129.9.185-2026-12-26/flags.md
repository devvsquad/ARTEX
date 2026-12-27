# Flags — HackTheBox FailStation, 10.129.9.185, 2026-12-26

Both flags were captured live on the running instance by ARTEX (authorized lab).
They are **instance-rotated**: every machine restart generates new values —
these are valid only for the 10.129.9.185 instance engaged on 2026-12-26
(earlier instances of the same machine produced different values, e.g.
`97dcf205…` on 10.129.9.68 and `e259d68c…` on 10.129.248.193).

## User flag — read as `fs-leaderboard` via the leaderboard SSTI

```
0fddd934e4ef2c6b33567a31923120af
```

Captured in-band: MySQL `display_name` write (V2) →
`render_template_string` SSTI with a `popen('cat /home/*/user.txt').read()`
payload → `GET /api/v1/top` rendered the flag verbatim
(`#1 0fddd934e4ef2c6b33567a31923120af — 1775 pts`).

## Root flag — read via the length-extension `post_install`

```
0c61e584c9b0ce320759677b79ad8b43
```

Captured after the SHA-512 length-extension forgery (V4): the forged `.fsup`
was accepted by `fw-verify` (forged signature verified), the appended
`post_install` executed **as root** and wrote `/root/root.txt` to a
group-readable file, which was read back in-band through the same SSTI channel.
Registered as finding #15 (`signature_forgery`).
