package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	actool "github.com/Autumn-27/norma/tool"
)

// Ported from Decepticon (github.com/BitterSecurity/Decepticon) tools/web/oauth.py,
// Apache-2.0. OAuth 2.0 / OIDC flow auditor: checks a callback URL for the
// canonical OAuth bugs — missing/predictable state (CSRF), missing nonce
// (OIDC replay), code in fragment, redirect_uri traversal/userinfo, missing
// or plain PKCE, implicit flow, wildcard scopes. Entirely offline: the agent
// pastes the callback (and optionally the initial authorize URL).

var oauthHexPattern = regexp.MustCompile(`^[0-9a-f]+$`)

type oauthFinding struct {
	ID             string `json:"id"`
	Severity       string `json:"severity"` // info|low|medium|high|critical
	Title          string `json:"title"`
	Detail         string `json:"detail,omitempty"`
	Recommendation string `json:"recommendation,omitempty"`
}

// oauthQueryParams parses query + fragment parameters (OIDC
// response_mode=fragment puts params in the fragment).
func oauthQueryParams(rawURL string) map[string][]string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return map[string][]string{}
	}
	out := map[string][]string{}
	for k, v := range u.Query() {
		out[k] = append(out[k], v...)
	}
	if u.Fragment != "" {
		frag, err := url.ParseQuery(u.Fragment)
		if err == nil {
			for k, v := range frag {
				out[k] = append(out[k], v...)
			}
		}
	}
	return out
}

func oauthSingle(params map[string][]string) map[string]string {
	single := map[string]string{}
	for k, v := range params {
		if len(v) > 0 {
			single[k] = v[0]
		} else {
			single[k] = ""
		}
	}
	return single
}

// oauthAnalyzeCallback inspects a callback URL (from oauth.py
// analyze_oauth_callback). initialURL is the authorize-endpoint URL the client
// sent the user to, when known — state/nonce are cross-checked against it.
func oauthAnalyzeCallback(callbackURL, initialURL string, publicClient bool) []oauthFinding {
	findings := []oauthFinding{}
	params := oauthQueryParams(callbackURL)
	single := oauthSingle(params)

	var initialSingle map[string]string
	if initialURL != "" {
		initialSingle = oauthSingle(oauthQueryParams(initialURL))
	}

	// Implicit flow.
	responseType := single["response_type"]
	if initialSingle != nil {
		if v, ok := initialSingle["response_type"]; ok && v != "" {
			responseType = v
		}
	}
	if responseType == "token" {
		findings = append(findings, oauthFinding{
			ID: "oauth.implicit-flow", Severity: "high", Title: "Implicit flow in use",
			Detail:         "response_type=token delivers the access token in the URL fragment, exposing it to history and referrers. Deprecated by RFC 9700.",
			Recommendation: "Use authorization code + PKCE instead.",
		})
	}

	// state.
	state := single["state"]
	if state == "" {
		findings = append(findings, oauthFinding{
			ID: "oauth.state-missing", Severity: "high", Title: "Callback has no state parameter",
			Detail:         "CSRF protection requires state. RFC 6749 §10.12.",
			Recommendation: "Always generate and validate a per-session state value.",
		})
	} else {
		entropy := shannonEntropy(state)
		if len(state) < 32 {
			findings = append(findings, oauthFinding{
				ID: "oauth.state-short", Severity: "medium", Title: "state parameter is too short",
				Detail: fmt.Sprintf("state=%q (%d chars). Below the RFC 6819 recommended 128-bit equivalent.", state, len(state)),
			})
		}
		if entropy < 2.5 && !oauthHexPattern.MatchString(state) || entropy < 2.5 {
			findings = append(findings, oauthFinding{
				ID: "oauth.state-low-entropy", Severity: "medium", Title: "state parameter has low Shannon entropy",
				Detail: fmt.Sprintf("entropy=%.2f bits/char — may be predictable.", entropy),
			})
		}
		if initialSingle != nil && initialSingle["state"] != "" && initialSingle["state"] != state {
			findings = append(findings, oauthFinding{
				ID: "oauth.state-mismatch", Severity: "critical", Title: "state returned by AS does not match initial value",
				Detail: fmt.Sprintf("initial=%q callback=%q. Authorisation server is not echoing the client's state.", initialSingle["state"], state),
			})
		}
	}

	// nonce (OIDC).
	scope := single["scope"]
	if initialSingle != nil && initialSingle["scope"] != "" {
		scope = initialSingle["scope"]
	}
	if oauthScopeHasWord(scope, "openid") {
		nonce := single["nonce"]
		if initialSingle != nil && initialSingle["nonce"] != "" {
			nonce = initialSingle["nonce"]
		}
		if nonce == "" {
			findings = append(findings, oauthFinding{
				ID: "oidc.nonce-missing", Severity: "high", Title: "OIDC flow without nonce",
				Detail:         "nonce is required for OIDC implicit / hybrid flows (OIDC Core §3.1.2).",
				Recommendation: "Generate a per-request nonce and verify it in the ID token.",
			})
		}
	}

	// code in fragment.
	if code := single["code"]; code != "" {
		if u, err := url.Parse(callbackURL); err == nil && u.Fragment != "" && strings.Contains(u.Fragment, "code=") {
			findings = append(findings, oauthFinding{
				ID: "oauth.code-in-fragment", Severity: "high", Title: "Authorization code delivered in URL fragment",
				Detail:         "Fragments are leaked via document.location and browser history.",
				Recommendation: "Use response_mode=query or form_post.",
			})
		}
	}

	// PKCE.
	if publicClient && initialSingle != nil {
		challenge := initialSingle["code_challenge"]
		switch {
		case challenge == "":
			findings = append(findings, oauthFinding{
				ID: "oauth.pkce-missing", Severity: "high", Title: "Public client without PKCE",
				Detail:         "RFC 9700 requires PKCE for all OAuth clients, especially public ones.",
				Recommendation: "Send code_challenge + code_challenge_method=S256.",
			})
		case strings.EqualFold(initialSingle["code_challenge_method"], "plain"):
			findings = append(findings, oauthFinding{
				ID: "oauth.pkce-plain", Severity: "medium", Title: "PKCE using plain method",
				Detail: "code_challenge_method=plain is weaker than S256 and forbidden for public clients.",
			})
		}
	}

	// redirect_uri hygiene.
	redirectURI := initialSingle["redirect_uri"]
	if redirectURI != "" {
		lower := strings.ToLower(redirectURI)
		if strings.Contains(lower, "%252e%252e") || strings.Contains(lower, "%2e%2e") || strings.Contains(redirectURI, "../") || strings.Contains(lower, "..%2f") {
			findings = append(findings, oauthFinding{
				ID: "oauth.redirect-uri-traversal", Severity: "high", Title: "redirect_uri contains path traversal",
				Detail:         fmt.Sprintf("redirect_uri=%q", redirectURI),
				Recommendation: "Validate redirect_uri against an exact-match allowlist.",
			})
		}
		if strings.Contains(redirectURI, "@") {
			findings = append(findings, oauthFinding{
				ID: "oauth.redirect-uri-userinfo", Severity: "medium", Title: "redirect_uri contains userinfo component",
				Detail: fmt.Sprintf("redirect_uri=%q — URL parser confusion candidate.", redirectURI),
			})
		}
	}

	// scope wildcards.
	if scope != "" {
		for _, s := range strings.Fields(scope) {
			if s == "*" || strings.EqualFold(s, "all") || strings.EqualFold(s, "admin") {
				findings = append(findings, oauthFinding{
					ID: "oauth.scope-wildcard", Severity: "medium", Title: "Scope contains wildcard / admin token",
					Detail: fmt.Sprintf("scope=%q — least-privilege violation.", scope),
				})
				break
			}
		}
	}

	return findings
}

func oauthScopeHasWord(scope, word string) bool {
	for _, s := range strings.Fields(scope) {
		if strings.EqualFold(s, word) {
			return true
		}
	}
	return false
}

type oauthAnalyzeInput struct {
	CallbackURL        string `json:"callback_url"`
	InitialRequestURL  string `json:"initial_request_url,omitempty"`
	PublicClient       bool   `json:"public_client,omitempty"`
}

func (t *ToolSet) oauthAnalyze() actool.CoreTool {
	return readTool("oauth_analyze",
		"Audit an OAuth 2.0 / OIDC authorization flow offline: paste the full callback URL (and optionally the initial authorize URL) and get structured findings — missing/short/low-entropy state (CSRF), state mismatch (critical), OIDC nonce absence, authorization code in fragment, redirect_uri path traversal or userinfo confusion, public client without PKCE or with plain method, implicit flow, wildcard scopes. No network; findings point at what to test with the browser/RawHTTP.",
		obj(map[string]any{
			"callback_url":         str("the full callback URL the authorization server redirected to, including query/fragment"),
			"initial_request_url":  str("optional: the authorize-endpoint URL the client originally sent (enables state/nonce cross-check and PKCE/redirect_uri checks)"),
			"public_client":        map[string]any{"type": "boolean", "description": "true when the client is a public client (SPA / mobile): enables the PKCE checks"},
		}, "callback_url"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var input oauthAnalyzeInput
			if err := json.Unmarshal(in, &input); err != nil {
				return actool.Errorf("oauth_analyze: invalid input"), nil
			}
			if strings.TrimSpace(input.CallbackURL) == "" {
				return actool.Errorf("oauth_analyze: callback_url is required"), nil
			}
			if len(input.CallbackURL) > 8192 || len(input.InitialRequestURL) > 8192 {
				return actool.Errorf("oauth_analyze: url exceeds 8KB"), nil
			}
			if _, err := url.Parse(input.CallbackURL); err != nil {
				return actool.Errorf("oauth_analyze: callback_url is not parseable as a URL"), nil
			}
			findings := oauthAnalyzeCallback(input.CallbackURL, input.InitialRequestURL, input.PublicClient)
			b, err := json.Marshal(map[string]any{"findings": findings, "count": len(findings)})
			if err != nil {
				return actool.Errorf("oauth_analyze: could not encode result"), nil
			}
			env := newDataEnvelope()
			return actool.Text(env.intro() + "\n\n" + env.wrap("oauth_analyze", string(b))), nil
		})
}
