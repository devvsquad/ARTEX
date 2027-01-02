package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"

	actool "github.com/Autumn-27/norma/tool"
)

// Ported from Decepticon (github.com/BitterSecurity/Decepticon) tools/web/session.py,
// Apache-2.0. Cookie / session analysis: framework fingerprint, structural
// decoding (JWT, base64-JSON), Shannon entropy, and transport-security flags.
// Entirely offline — the agent pastes cookie data, no network.

// shannonEntropy is shared with oauth_analyze.
func shannonEntropy(s string) float64 {
	if s == "" {
		return 0
	}
	freq := map[rune]int{}
	for _, ch := range s {
		freq[ch]++
	}
	var entropy float64
	length := float64(len(s))
	for _, count := range freq {
		p := float64(count) / length
		entropy -= p * math.Log2(p)
	}
	return entropy
}

var cookieFrameworkByName = map[string]string{
	"sessionid": "Django", "csrftoken": "Django", "session": "Flask",
	"_session_id": "Rails", "_rails_session": "Rails", "rack.session": "Rack",
	"connect.sid": "Express (connect)", "express.sid": "Express",
	"laravel_session": "Laravel", "xsrf-token": "Angular",
	"asp.net_sessionid": "ASP.NET", ".aspxauth": "ASP.NET Forms",
	"phpsessid": "PHP", "jsessionid": "Java Servlet", "ci_session": "CodeIgniter",
	"symfony": "Symfony", "yii_csrf_token": "Yii2", "dmg_session": "Spring Security",
	"remember_token": "Devise / custom",
}

var cookieB64Pattern = regexp.MustCompile(`^[A-Za-z0-9+/_\-]+={0,2}$`)

type cookieAnalysis struct {
	Name           string         `json:"name"`
	ValueShown     string         `json:"value"`
	Framework      string         `json:"framework,omitempty"`
	Format         string         `json:"format"`
	Decoded        any            `json:"decoded,omitempty"`
	ShannonEntropy float64        `json:"shannon_entropy"`
	Findings       []string       `json:"findings,omitempty"`
	Claims         map[string]any `json:"-"`
}

// cookieTryJWT decodes a JWT-shaped value (3 segments) as header+payload.
func cookieTryJWT(value string) (map[string]any, bool) {
	if strings.Count(value, ".") != 2 {
		return nil, false
	}
	parts := strings.Split(value, ".")
	decode := func(seg string) (map[string]any, bool) {
		b, err := jwtToolkitB64Decode(seg)
		if err != nil {
			return nil, false
		}
		m := map[string]any{}
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, false
		}
		return m, true
	}
	h, ok1 := decode(parts[0])
	b, ok2 := decode(parts[1])
	if !ok1 || !ok2 {
		return nil, false
	}
	return map[string]any{"header": h, "body": b}, true
}

// cookieTryB64JSON decodes a base64url value as JSON.
func cookieTryB64JSON(value string) (any, bool) {
	if !cookieB64Pattern.MatchString(value) {
		return nil, false
	}
	b, err := jwtToolkitB64Decode(strings.TrimRight(value, "="))
	if err != nil {
		return nil, false
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, false
	}
	return v, true
}

// cookieRunAnalyze analyses one cookie (from session.py analyze_cookie).
func cookieRunAnalyze(name, value string, secure, httpOnly bool, sameSite string) *cookieAnalysis {
	a := &cookieAnalysis{
		Name:           name,
		ValueShown:     value,
		Format:         "opaque",
		ShannonEntropy: shannonEntropy(value),
		Findings:       []string{},
	}
	if fw, ok := cookieFrameworkByName[strings.ToLower(name)]; ok {
		a.Framework = fw
	}
	if len(value) > 120 {
		a.ValueShown = value[:120] + "..."
	}

	if j, ok := cookieTryJWT(value); ok {
		a.Format = "jwt"
		a.Decoded = j
		a.Findings = append(a.Findings, "cookie is a JWT — run jwt_toolkit parse for deep analysis (alg-none / key-confusion / crack)")
	} else if v, ok := cookieTryB64JSON(value); ok {
		a.Format = "base64-json"
		a.Decoded = v
		a.Findings = append(a.Findings, "cookie is base64-encoded JSON — signed-cookie candidate")
	} else if cookieB64Pattern.MatchString(value) && len(value) >= 16 {
		a.Format = "base64-opaque"
	}

	if a.ShannonEntropy < 3.0 && a.Format == "opaque" {
		a.Findings = append(a.Findings, fmt.Sprintf("low Shannon entropy (%.2f) — predictable session ID candidate", a.ShannonEntropy))
	}
	if len(value) < 12 {
		a.Findings = append(a.Findings, fmt.Sprintf("cookie value too short (%d chars)", len(value)))
	}
	if !secure {
		a.Findings = append(a.Findings, "Secure flag not set — cookie can be sent over plain HTTP")
	}
	if !httpOnly && a.Framework != "" {
		a.Findings = append(a.Findings, "HttpOnly not set on a session cookie — XSS can steal it")
	}
	if sameSite == "" || strings.EqualFold(sameSite, "none") {
		a.Findings = append(a.Findings, "SameSite not set or None — cookie MAY be sent on cross-site requests (CSRF risk)")
	}
	// __Host- prefix rules (RFC 6265bis): a mis-prefixed cookie is a finding.
	if strings.HasPrefix(name, "__Host-") {
		if !secure || sameSite == "" {
			a.Findings = append(a.Findings, "__Host- prefix requires Secure and SameSite=Lax-or-strict — server may be mis-prefixed; browsers may reject or downgrade it")
		}
	}
	return a
}

// ---- Set-Cookie bulk input ----

type cookieHeaderInput struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Secure   *bool  `json:"secure,omitempty"`
	HTTPOnly *bool  `json:"http_only,omitempty"`
	SameSite string `json:"same_site,omitempty"`
}

// cookieParseSetCookie parses one raw Set-Cookie line into its attributes.
func cookieParseSetCookie(line string) cookieHeaderInput {
	input := cookieHeaderInput{}
	parts := strings.Split(line, ";")
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		kv := strings.SplitN(p, "=", 2)
		key := strings.TrimSpace(kv[0])
		val := ""
		if len(kv) == 2 {
			val = strings.TrimSpace(kv[1])
		}
		if i == 0 {
			input.Name, input.Value = key, val
			continue
		}
		switch strings.ToLower(key) {
		case "secure":
			t := true
			input.Secure = &t
		case "httponly":
			t := true
			input.HTTPOnly = &t
		case "samesite":
			input.SameSite = val
		}
	}
	return input
}

type cookieAnalyzeInput struct {
	Cookies []cookieHeaderInput `json:"cookies,omitempty"`
	Raw     []string            `json:"raw_set_cookie,omitempty"`
}

func (t *ToolSet) cookieAnalyze() actool.CoreTool {
	return readTool("cookie_analyze",
		"Analyse cookies offline: framework fingerprint (Django/Flask/Rails/Express/Laravel/ASP.NET/PHP/Spring/...), structural decode (JWT → pair with jwt_toolkit, base64-JSON signed cookies), Shannon-entropy weak-session detection, and Secure/HttpOnly/SameSite/__Host- transport findings. Input raw Set-Cookie header lines or structured cookie entries. No network.",
		obj(map[string]any{
			"raw_set_cookie": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "raw Set-Cookie header lines, e.g. \"session=abc; HttpOnly; SameSite=Lax\"",
			},
			"cookies": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name":       str("cookie name"),
						"value":      str("cookie value"),
						"secure":     map[string]any{"type": "boolean", "description": "Secure attribute set?"},
						"http_only":  map[string]any{"type": "boolean", "description": "HttpOnly attribute set?"},
						"same_site":  str("SameSite attribute value, if any"),
					},
					"required": []any{"name", "value"},
				},
			},
		}),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var input cookieAnalyzeInput
			if err := json.Unmarshal(in, &input); err != nil {
				return actool.Errorf("cookie_analyze: invalid input"), nil
			}
			cookies := input.Cookies
			for _, raw := range input.Raw {
				if len(raw) > 4096 {
					return actool.Errorf("cookie_analyze: Set-Cookie line exceeds 4KB"), nil
				}
				cookies = append(cookies, cookieParseSetCookie(raw))
			}
			if len(cookies) == 0 {
				return actool.Errorf("cookie_analyze: provide cookies or raw_set_cookie"), nil
			}
			if len(cookies) > 25 {
				return actool.Errorf("cookie_analyze: at most 25 cookies per call"), nil
			}
			out := make([]*cookieAnalysis, 0, len(cookies))
			for _, c := range cookies {
				secure := c.Secure != nil && *c.Secure
				httpOnly := c.HTTPOnly != nil && *c.HTTPOnly
				out = append(out, cookieRunAnalyze(c.Name, c.Value, secure, httpOnly, c.SameSite))
			}
			b, err := json.Marshal(map[string]any{"analyzed": len(out), "cookies": out})
			if err != nil {
				return actool.Errorf("cookie_analyze: could not encode result"), nil
			}
			env := newDataEnvelope()
			return actool.Text(env.intro() + "\n\n" + env.wrap("cookie_analyze", string(b))), nil
		})
}
