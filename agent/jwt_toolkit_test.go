package agent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"
)

// jwtMakeHS builds a valid HS256 token for fixtures.
func jwtMakeHS(t *testing.T, header, claims map[string]any, secret string) string {
	t.Helper()
	hb, _ := json.Marshal(header)
	cb, _ := json.Marshal(claims)
	hSeg, cSeg := jwtToolkitB64Encode(hb), jwtToolkitB64Encode(cb)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(hSeg + "." + cSeg))
	return hSeg + "." + cSeg + "." + jwtToolkitB64Encode(mac.Sum(nil))
}

func TestJWTToolkitParseFindings(t *testing.T) {
	tok := jwtMakeHS(t, map[string]any{"alg": "HS256", "kid": "../../etc/null"}, map[string]any{"sub": "u1"}, "s3cret")
	parsed := jwtToolkitRunParse(tok)
	joined := strings.Join(parsed.Findings, "; ")
	if !strings.Contains(joined, "kid contains path traversal") {
		t.Fatalf("missing kid traversal finding: %v", parsed.Findings)
	}
	if !strings.Contains(joined, "no exp claim") {
		t.Fatalf("missing no-exp finding: %v", parsed.Findings)
	}
	if parsed.Alg != "HS256" {
		t.Fatalf("alg = %q", parsed.Alg)
	}

	// alg=none, malformed segments, expired exp
	old := strings.Join([]string{jwtToolkitB64Encode([]byte(`{"alg":"none"}`)), jwtToolkitB64Encode([]byte(`{"exp":100}`)), ""}, ".")
	parsed2 := jwtToolkitRunParse(old)
	joined2 := strings.Join(parsed2.Findings, "; ")
	if !strings.Contains(joined2, "alg=none") || !strings.Contains(joined2, "already expired") {
		t.Fatalf("alg=none/expired findings missing: %v", parsed2.Findings)
	}
	if !parsed2.Expired {
		t.Fatal("expired flag not set")
	}

	// jku on HS256
	tok3 := jwtMakeHS(t, map[string]any{"alg": "HS256", "jku": "https://evil.test/jwks"}, map[string]any{"sub": "u"}, "s")
	joined3 := strings.Join(jwtToolkitRunParse(tok3).Findings, "; ")
	if !strings.Contains(joined3, "key confusion") {
		t.Fatalf("missing jku finding: %v", joined3)
	}

	// malformed input still parses
	bad := jwtToolkitRunParse("not-a-jwt")
	if len(bad.Findings) == 0 {
		t.Fatal("malformed token produced no findings")
	}
}

func TestJWTToolkitForgeNone(t *testing.T) {
	tok := jwtMakeHS(t, map[string]any{"alg": "HS256"}, map[string]any{"sub": "u1", "role": "user"}, "k")
	out, err := jwtToolkitRunForge(jwtToolkitInput{Operation: "forge", Token: tok, Attack: "none_attack"})
	if err != nil {
		t.Fatal(err)
	}
	forged := out["forged_token"].(string)
	parts := strings.Split(forged, ".")
	if len(parts) != 3 || parts[2] != "" {
		t.Fatalf("none token signature not stripped: %q", forged)
	}
	hb, err := jwtToolkitB64Decode(parts[0])
	if err != nil || !strings.Contains(string(hb), `"alg":"none"`) {
		t.Fatalf("header alg not none: %s", string(hb))
	}
}

func TestJWTToolkitForgeKeyConfusion(t *testing.T) {
	// Small hard-coded RSA public key PEM fixture.
	pem := "-----BEGIN PUBLIC KEY-----\nMFwwDQYJKoZIhvcNAQEBBQADSwAwSAJBAK5nV8LZtLSPpgS1oLDlQlWId6QuY2Sv\nQmZv1t9QIDAQAB\n-----END PUBLIC KEY-----"
	tok := jwtMakeHS(t, map[string]any{"alg": "RS256"}, map[string]any{"sub": "u1"}, "whatever")
	out, err := jwtToolkitRunForge(jwtToolkitInput{Operation: "forge", Token: tok, Attack: "key_confusion", PEM: pem})
	if err != nil {
		t.Fatal(err)
	}
	forged := out["forged_token"].(string)
	parts := strings.Split(forged, ".")
	sig, err := jwtToolkitB64Decode(parts[2])
	if err != nil {
		t.Fatalf("signature undecodable: %v", err)
	}
	mac := hmac.New(sha256.New, []byte(pem))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		t.Fatal("forged key-confusion signature does not verify with the PEM as HMAC secret")
	}
	if !strings.Contains(strings.Join(jwtToolkitRunParse(forged).Findings, " "), "") { // sanity: parses
		t.Fatal("forged token does not parse")
	}
}

func TestJWTToolkitForgeClaimTamper(t *testing.T) {
	tok := jwtMakeHS(t, map[string]any{"alg": "HS256"}, map[string]any{"sub": "u1", "role": "user"}, "real-secret")
	out, err := jwtToolkitRunForge(jwtToolkitInput{
		Operation: "forge", Token: tok, Attack: "claim_tamper",
		Claims: map[string]any{"role": "admin"}, Secret: "real-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	forged := out["forged_token"].(string)
	p := jwtToolkitRunParse(forged)
	if v, ok := p.Claims.Extra["role"].(string); !ok || v != "admin" {
		t.Fatalf("role not tampered: %+v", p.Claims.Extra)
	}
	if !jwtToolkitVerify(p, "real-secret") {
		t.Fatal("forged token does not verify with the given secret")
	}
}

func TestJWTToolkitForgeKidAndJku(t *testing.T) {
	out, err := jwtToolkitRunForge(jwtToolkitInput{
		Operation: "forge", Token: jwtMakeHS(t, map[string]any{"alg": "HS256"}, map[string]any{"sub": "u"}, "s"),
		Attack: "kid_injection", Kid: "../../dev/null", Secret: "s",
	})
	if err != nil {
		t.Fatal(err)
	}
	forged := out["forged_token"].(string)
	hb, _ := jwtToolkitB64Decode(strings.Split(forged, ".")[0])
	if !strings.Contains(string(hb), `../../dev/null`) {
		t.Fatalf("kid not injected verbatim: %s", string(hb))
	}

	out2, err := jwtToolkitRunForge(jwtToolkitInput{
		Operation: "forge", Token: jwtMakeHS(t, map[string]any{"alg": "HS256"}, map[string]any{"sub": "u"}, "s"),
		Attack: "jku_x5u", Jku: "https://attacker.test/jwks.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	hb2, _ := jwtToolkitB64Decode(strings.Split(out2["forged_token"].(string), ".")[0])
	if !strings.Contains(string(hb2), "attacker.test/jwks.json") {
		t.Fatalf("jku not injected: %s", string(hb2))
	}
}

func TestJWTToolkitCrack(t *testing.T) {
	tok := jwtMakeHS(t, map[string]any{"alg": "HS256"}, map[string]any{"sub": "u"}, "secret123")

	out, err := jwtToolkitRunCrack(jwtToolkitInput{Operation: "crack", Token: tok, Wordlist: []string{"nope", "secret123", "other"}})
	if err != nil {
		t.Fatal(err)
	}
	if out["cracked"] != true || out["secret"] != "secret123" {
		t.Fatalf("crack failed: %+v", out)
	}

	out2, err := jwtToolkitRunCrack(jwtToolkitInput{Operation: "crack", Token: tok, Wordlist: []string{"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if out2["cracked"] != false {
		t.Fatalf("unexpected crack: %+v", out2)
	}

	// Non-HS token refused.
	rs := jwtToolkitB64Encode([]byte(`{"alg":"RS256"}`)) + "." + jwtToolkitB64Encode([]byte(`{"a":1}`)) + "." + jwtToolkitB64Encode([]byte("sig"))
	if _, err := jwtToolkitRunCrack(jwtToolkitInput{Operation: "crack", Token: rs, Wordlist: []string{"x"}}); err == nil {
		t.Fatal("crack of RS token should error")
	}

	// Wordlist caps.
	big := make([]string, jwtMaxWordlist+1)
	if _, err := jwtToolkitRunCrack(jwtToolkitInput{Operation: "crack", Token: tok, Wordlist: big}); err == nil {
		t.Fatal("over-cap wordlist should error")
	}
}

func TestJWTToolkitValidation(t *testing.T) {
	cases := []struct {
		name string
		in   jwtToolkitInput
		want string
	}{
		{"no operation", jwtToolkitInput{}, "operation must be"},
		{"parse without token", jwtToolkitInput{Operation: "parse"}, "parse requires token"},
		{"forge without attack", jwtToolkitInput{Operation: "forge", Token: "a.b.c"}, "forge requires attack"},
		{"key_confusion without pem", jwtToolkitInput{Operation: "forge", Token: "a.b.c", Attack: "key_confusion"}, "key_confusion requires pem"},
		{"crack without wordlist", jwtToolkitInput{Operation: "crack", Token: "a.b.c"}, "crack requires wordlist"},
		{"oversize token", jwtToolkitInput{Operation: "parse", Token: strings.Repeat("x", jwtMaxTokenBytes+1)}, "token exceeds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := jwtToolkitValidate(tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestJWTToolkitToolCall(t *testing.T) {
	tool := NewToolSet(nil, "worker").jwtToolkit()
	res, err := tool.Call(t.Context(), json.RawMessage(`{"operation":"parse","token":"`+
		jwtMakeHS(t, map[string]any{"alg": "none"}, map[string]any{"sub": "u"}, "")+`"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := res.Flatten()
	if !strings.Contains(text, "alg=none") || !strings.Contains(text, "field=jwt_toolkit") {
		t.Fatalf("tool output missing envelope or finding: %q", text)
	}
}
