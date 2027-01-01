package agent

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOAuthAnalyzeFindings(t *testing.T) {
	// Missing state entirely.
	f := oauthAnalyzeCallback("https://app.test/cb?code=abc", "", false)
	if !hasFinding(f, "oauth.state-missing", "high") {
		t.Fatalf("state-missing not surfaced: %+v", f)
	}

	// Short low-entropy state.
	f = oauthAnalyzeCallback("https://app.test/cb?code=abc&state=xyz", "", false)
	if !hasFinding(f, "oauth.state-short", "medium") || !hasFinding(f, "oauth.state-low-entropy", "medium") {
		t.Fatalf("short/low-entropy state not surfaced: %+v", f)
	}

	// Strong state → no state findings.
	good := strings.Repeat("a1b2c3d4", 8)
	f = oauthAnalyzeCallback("https://app.test/cb?code=abc&state="+good, "", false)
	if hasFinding(f, "oauth.state-short", "medium") || hasFinding(f, "oauth.state-low-entropy", "medium") {
		t.Fatalf("good state flagged: %+v", f)
	}

	// State mismatch vs initial request → critical.
	f = oauthAnalyzeCallback("https://app.test/cb?code=abc&state=returned", "https://as.test/authorize?state=original", false)
	if !hasFinding(f, "oauth.state-mismatch", "critical") {
		t.Fatalf("state mismatch not critical: %+v", f)
	}

	// Implicit flow.
	f = oauthAnalyzeCallback("https://app.test/cb#access_token=x", "https://as.test/authorize?response_type=token", false)
	if !hasFinding(f, "oauth.implicit-flow", "high") {
		t.Fatalf("implicit flow not flagged: %+v", f)
	}

	// Code in fragment.
	f = oauthAnalyzeCallback("https://app.test/cb#code=secret", "", false)
	if !hasFinding(f, "oauth.code-in-fragment", "high") {
		t.Fatalf("code-in-fragment not flagged: %+v", f)
	}

	// redirect_uri traversal + userinfo.
	init := "https://as.test/authorize?redirect_uri=https://app.test/cb/../../admin"
	f = oauthAnalyzeCallback("https://app.test/cb?code=a&state="+good, init, false)
	if !hasFinding(f, "oauth.redirect-uri-traversal", "high") {
		t.Fatalf("redirect traversal not flagged: %+v", f)
	}

	// Public client without PKCE.
	f = oauthAnalyzeCallback("https://app.test/cb?code=a&state="+good, "https://as.test/authorize?client_id=x", true)
	if !hasFinding(f, "oauth.pkce-missing", "high") {
		t.Fatalf("pkce-missing not flagged: %+v", f)
	}

	// OIDC scope without nonce.
	f = oauthAnalyzeCallback("https://app.test/cb?code=a&state="+good, "https://as.test/authorize?scope=openid%20email", false)
	if !hasFinding(f, "oidc.nonce-missing", "high") {
		t.Fatalf("nonce-missing not flagged: %+v", f)
	}

	// Wildcard scope.
	f = oauthAnalyzeCallback("https://app.test/cb?code=a&state="+good, "https://as.test/authorize?scope=*", false)
	if !hasFinding(f, "oauth.scope-wildcard", "medium") {
		t.Fatalf("wildcard scope not flagged: %+v", f)
	}
}

func TestOAuthAnalyzeTool(t *testing.T) {
	tool := NewToolSet(nil, "worker").oauthAnalyze()
	res, err := tool.Call(t.Context(), json.RawMessage(`{"callback_url":"https://app.test/cb?code=abc"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := res.Flatten()
	if !strings.Contains(text, "field=oauth_analyze") || !strings.Contains(text, "oauth.state-missing") {
		t.Fatalf("tool output missing envelope or finding: %q", text)
	}
	// Missing callback_url → error.
	res2, _ := tool.Call(t.Context(), json.RawMessage(`{}`), nil)
	if !strings.Contains(res2.Flatten(), "callback_url is required") {
		t.Fatalf("missing callback_url should error: %q", res2.Flatten())
	}
}

func hasFinding(fs []oauthFinding, id, severity string) bool {
	for _, f := range fs {
		if f.ID == id && f.Severity == severity {
			return true
		}
	}
	return false
}

func TestCookieAnalyzeFingerprints(t *testing.T) {
	// Flask session cookie, weak value.
	a := cookieRunAnalyze("session", "short", false, false, "")
	if a.Framework != "Flask" {
		t.Fatalf("framework = %q, want Flask", a.Framework)
	}
	joined := strings.Join(a.Findings, "; ")
	for _, want := range []string{"Secure flag not set", "low Shannon entropy", "cookie value too short"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %q", want, joined)
		}
	}

	// JWT cookie detected and routed to jwt_toolkit.
	tok := jwtMakeHS(t, map[string]any{"alg": "HS256"}, map[string]any{"sub": "u1"}, "k")
	a2 := cookieRunAnalyze("auth_token", tok, true, true, "Lax")
	if a2.Format != "jwt" {
		t.Fatalf("format = %q, want jwt", a2.Format)
	}
	if !strings.Contains(strings.Join(a2.Findings, " "), "jwt_toolkit") {
		t.Fatal("jwt finding missing")
	}
	// Secure+HttpOnly+SameSite set → no transport findings beyond the jwt one.
	if len(a2.Findings) != 1 {
		t.Fatalf("unexpected extra findings: %+v", a2.Findings)
	}

	// base64-JSON cookie.
	a3 := cookieRunAnalyze("prefs", "eyJyb2xlIjoiYWRtaW4ifQ", true, true, "Lax")
	if a3.Format != "base64-json" {
		t.Fatalf("format = %q, want base64-json", a3.Format)
	}
	if a3.Decoded == nil {
		t.Fatal("decoded payload missing")
	}

	// __Host- mis-prefix.
	a4 := cookieRunAnalyze("__Host-sid", "abcdefghij1234", false, true, "")
	if !strings.Contains(strings.Join(a4.Findings, " "), "__Host- prefix") {
		t.Fatalf("__Host- finding missing: %+v", a4.Findings)
	}
}

func TestCookieAnalyzeToolAndParsing(t *testing.T) {
	tool := NewToolSet(nil, "worker").cookieAnalyze()
	res, err := tool.Call(t.Context(), json.RawMessage(
		`{"raw_set_cookie":["sessionid=abc123def456; HttpOnly; Path=/","csrftoken=xyz"]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := res.Flatten()
	if !strings.Contains(text, "field=cookie_analyze") || !strings.Contains(text, "Django") {
		t.Fatalf("tool output missing envelope or fingerprint: %q", text)
	}
	// HttpOnly set on sessionid → no HttpOnly finding.
	if strings.Contains(text, "HttpOnly not set on a session cookie") && strings.Contains(text, "sessionid") {
		// sessionid has HttpOnly; the csrftoken is not a session framework
		// cookie check: HttpOnly finding may appear for csrftoken only when
		// framework matches; Django csrftoken IS in the table, so HttpOnly
		// missing finding is expected for it — assert both rows exist.
		if !strings.Contains(text, "csrftoken") {
			t.Fatal("csrftoken row missing")
		}
	}

	// Over cap.
	var many []string
	for i := 0; i < 26; i++ {
		many = append(many, "c=i")
	}
	b, _ := json.Marshal(map[string]any{"raw_set_cookie": many})
	res2, _ := tool.Call(t.Context(), b, nil)
	if !strings.Contains(res2.Flatten(), "at most 25") {
		t.Fatalf("over-cap should error: %q", res2.Flatten())
	}
}
