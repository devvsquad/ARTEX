---
name: engagement-guardrails
description: >
  Hard-won engagement discipline rules that gate EXPLOITATION choices. Use
  BEFORE escalating any finding (SSTI, injection, auth bypass) and BEFORE any
  brute-force: (1) input-field x renderer inventory before template-injection
  exploitation, (2) brute-force budget rule, (3) hash length-extension trigger
  rule. Loaded on every active engagement.
---

# Engagement guardrails

Three rules that gate escalation work. Each exists because skipping it cost a
real engagement real hours.

## 1. Input-field x renderer inventory (the Takeoff lesson)

Before attempting ANY template-injection escape or exploit:

1. Enumerate EVERY user-controlled input field on the target: form fields, JSON
   body keys, headers, cookies, URL params, file names, stored objects that get
   re-rendered later (notes, messages, campaign titles, profile fields,
   inventory items — second-order sinks).
2. For each field, identify the SERVER-SIDE renderer that consumes it: template
   engine (Go text/template, Handlebars, Jinja2, EJS, ERB, Pebble, Thymeleaf,
   Velocity...), email templater, PDF/report generator, export pipeline.
3. Build the inventory as an explicit table (field -> endpoint -> renderer ->
   escape surface) BEFORE firing payloads. Probe create AND edit paths for the
   same field — they often use different renderers.
4. Only then pick the injection point with the richest escape surface.

Why: a 10-hour SSTI hunt missed a trivially exploitable Go text/template
`.File` method sink in ticket notes because effort concentrated on the obvious
message-body field; the notes field was never inventoried. The inventory is
cheap; the miss is not.

## 2. Brute-force budget rule

Operator directive: logic flaws first, brute force only as a budgeted last
resort.

1. Exhaust credential-free paths first: leaked secrets, config endpoints, SSTI
   environ reads, default/documented creds, source disclosure, IDOR.
2. Before ANY brute force, write the budget down: target list size, request
   rate, wall-clock cost, and what success buys that a logic path cannot.
3. Never brute-force during active recon; schedule it as a distinct intent with
   an explicit cap (e.g. <= 500 requests or <= 15 min) and stop on that cap.
4. A failed brute costs the budget AND detection surface. A found logic flaw
   costs one request.

## 3. Hash length-extension trigger rule

Whenever a signature/token has the shape `sig = H(secret || data)` (secret
PREFIXES the data — the classic `fw-verify`, signed-query, cookie-MAC pattern):

1. It is forgeable by length extension. Attempt it BEFORE declaring the scheme
   unforgeable. `hash_extender` is installed in this image
   (supports MD4/MD5/SHA1/SHA256/SHA512).
2. Recipe: recover data+sig, guess key length (try 8..64), append
   `&admin=true`-style suffix, emit (data || glue || suffix, new_sig).
3. For SHA-512 note the 128-bit length field; jget-style parsers that take the
   LAST `{...}` block accept the extension naturally.

Confirmed paid example: FailStation `fw-verify` (SHA-512, 16-byte key).
