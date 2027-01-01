package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/egress"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/sandbox"
	actool "github.com/Autumn-27/norma/tool"
)

const (
	cveSearchMaxResponseBytes   = 1 << 20
	cveSearchMaxToolRecordBytes = 16 << 10
	cveSearchMaxRenderedBytes   = 24 << 10
	cveSearchCacheTTL           = 15 * time.Minute
	cveSearchCacheEntries       = 128
	cveSearchTimeout            = 10 * time.Second
	cveSearchBaseURL            = "https://services.nvd.nist.gov/rest/json/cves/2.0"
)

var processCVESearch = newCVESearchClient(nil, cveSearchBaseURL, cveSearchMaxResponseBytes, cveSearchCacheTTL)

type cveSearchEntry struct {
	body      string
	expiresAt time.Time
}

// cveSearchClient searches NVD API 2.0 by keyword/CPE for CVE reconnaissance.
// It never accepts a target host, URL, or other target-controlled value.
type cveSearchClient struct {
	httpClient  *http.Client
	baseURL     string
	maxBytes    int64
	ttl         time.Duration
	now         func() time.Time
	policyAware bool

	mu    sync.Mutex
	cache map[string]cveSearchEntry
}

func newCVESearchClient(client *http.Client, baseURL string, maxBytes int64, ttl time.Duration) *cveSearchClient {
	policyAware := client == nil
	if client == nil {
		client = &http.Client{
			Timeout: cveSearchTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	if maxBytes <= 0 {
		maxBytes = cveSearchMaxResponseBytes
	}
	if ttl <= 0 {
		ttl = cveSearchCacheTTL
	}
	return &cveSearchClient{
		httpClient:  client,
		baseURL:     strings.TrimRight(baseURL, "/"),
		maxBytes:    maxBytes,
		ttl:         ttl,
		now:         time.Now,
		policyAware: policyAware,
		cache:       make(map[string]cveSearchEntry),
	}
}

func (c *cveSearchClient) requestClient(ctx context.Context, proxy, caCert string) (*http.Client, func(), error) {
	if !c.policyAware {
		return c.httpClient, func() {}, nil
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	if proxy != "" {
		proxyURL, err := url.Parse(proxy)
		if err != nil || proxyURL.Scheme == "" || proxyURL.Host == "" {
			transport.CloseIdleConnections()
			return nil, func() {}, errors.New("configured CVE search proxy is invalid")
		}
		transport.Proxy = http.ProxyURL(proxyURL)
	}
	if caCert != "" {
		pem, err := os.ReadFile(caCert)
		if err != nil {
			transport.CloseIdleConnections()
			return nil, func() {}, errors.New("configured CVE search proxy certificate is unavailable")
		}
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			transport.CloseIdleConnections()
			return nil, func() {}, errors.New("configured CVE search proxy certificate is invalid")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	_, scoped := intercept.TargetScopeFromContext(ctx)
	dial := intercept.PinnedDialer("cve_search", scoped)
	if SandboxRequired() {
		policyFn := func(callCtx context.Context) *sandbox.EgressPolicy {
			if _, ok := SandboxRunInfoFromContext(callCtx); ok {
				return SandboxEgressPolicy(callCtx)
			}
			return SandboxEgressPolicy(ctx)
		}
		if proxyFor := transport.Proxy; proxyFor != nil {
			transport.Proxy = func(request *http.Request) (*url.URL, error) {
				policy := policyFn(request.Context())
				if policy == nil {
					return nil, errors.New("sandbox cve_search blocked: missing task egress policy")
				}
				if _, err := policy.ResolveAndCheck(request.Context(), request.URL.Hostname()); err != nil {
					return nil, fmt.Errorf("sandbox cve_search blocked: %w", err)
				}
				return proxyFor(request)
			}
		}
		dial = sandboxScopeDialContextDynamic("cve_search", policyFn, SandboxProxyHop(proxy), dial)
	}
	transport.DialContext = dial
	client := *c.httpClient
	client.Transport = transport
	return &client, transport.CloseIdleConnections, nil
}

func defaultCVESearchClient() *cveSearchClient {
	return processCVESearch
}

type cveSearchInput struct {
	Keyword  string `json:"keyword"`
	CPE      string `json:"cpe"`
	Severity string `json:"severity"`
	Results  int    `json:"results"`
}

type cveSearchResultItem struct {
	CVEID       string   `json:"cve_id"`
	Description string   `json:"description"`
	CVSSScore   float64  `json:"cvss_score"`
	CVSSVector  string   `json:"cvss_vector"`
	Severity    string   `json:"severity"`
	Published   string   `json:"published"`
	References  []string `json:"references"`
	KEV         bool     `json:"kev,omitempty"`
}

type cveSearchOutput struct {
	Total      int                   `json:"total"`
	Returned   int                   `json:"returned"`
	Results    []cveSearchResultItem `json:"results,omitempty"`
	Truncated  bool                  `json:"truncated,omitempty"`
}

func (c *cveSearchClient) search(ctx context.Context, in cveSearchInput, proxy, caCert string) (string, error) {
	if c == nil || c.httpClient == nil || c.baseURL == "" {
		return "", errors.New("CVE search is unavailable while ARTEX is offline")
	}

	// Build cache key from normalized input
	cacheKey := buildCacheKey(in)

	requestURL := buildSearchURL(c.baseURL, in)
	if result := intercept.GateRenderedURL(ctx, "cve_search", requestURL); result.Code != "" {
		message := "CVE search blocked by task target policy (" + result.Code + ")"
		if result.Reason != "" {
			message += ": " + result.Reason
		}
		return "", errors.New(message)
	}
	if SandboxRequired() {
		policyCtx, cancel := context.WithTimeout(ctx, cveSearchTimeout)
		defer cancel()
		policy := SandboxEgressPolicy(policyCtx)
		if policy == nil {
			return "", errors.New("CVE search blocked by task sandbox egress policy: missing task policy")
		}
		if err := policy.CheckURL(policyCtx, requestURL); err != nil {
			if errors.Is(err, sandbox.ErrEgressDNS) {
				return "", errors.New("CVE search could not resolve the NVD host")
			}
			return "", fmt.Errorf("CVE search blocked by task sandbox egress policy: %w", err)
		}
	}

	requestCtx, cancel := context.WithTimeout(ctx, cveSearchTimeout)
	defer cancel()
	now := c.now()
	c.mu.Lock()
	if cached, ok := c.cache[cacheKey]; ok {
		if now.Before(cached.expiresAt) {
			c.mu.Unlock()
			return cached.body, nil
		}
		delete(c.cache, cacheKey)
	}
	c.mu.Unlock()

	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, requestURL, nil)
	if err != nil {
		return "", errors.New("CVE search request could not be prepared")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "ARTEX-cve-search")
	if proxy != "" && caCert != "" && !SandboxRequired() {
		proxy = RecordingProxyTaskURLFor(proxy, recordingProxyTaskID(ctx, nil), false)
	}
	requestClient, closeTransport, err := c.requestClient(requestCtx, proxy, caCert)
	if err != nil {
		return "", err
	}
	defer closeTransport()

	type fetchedRecord struct {
		status int
		body   []byte
	}
	fetched, err := egress.Do(egress.Current(), requestCtx, request.URL, func() (*fetchedRecord, error) {
		response, err := requestClient.Do(request)
		if err != nil {
			if errors.Is(err, sandbox.ErrEgressDNS) {
				return nil, errors.New("CVE search could not resolve the NVD host")
			}
			if code, blocked := intercept.IsTargetBlocked(err); blocked {
				return nil, fmt.Errorf("CVE search blocked by task target policy (%s): %s", code, err.Error())
			}
			if SandboxRequired() && strings.Contains(err.Error(), "proxyconnect tcp: Forbidden") {
				if policy := SandboxEgressPolicy(request.Context()); policy != nil {
					if policyErr := policy.CheckURL(request.Context(), requestURL); policyErr != nil {
						if errors.Is(policyErr, sandbox.ErrEgressDNS) {
							return nil, errors.New("CVE search could not resolve the NVD host")
						}
						return nil, fmt.Errorf("CVE search blocked by task sandbox egress policy: %w", policyErr)
					}
				}
			}
			if strings.Contains(err.Error(), "sandbox cve_search blocked") {
				return nil, fmt.Errorf("CVE search blocked by task sandbox egress policy: %s", err.Error())
			}
			return nil, errors.New("CVE search is unavailable (offline or upstream error)")
		}
		defer response.Body.Close()
		limited := io.LimitReader(response.Body, c.maxBytes+1)
		body, err := io.ReadAll(limited)
		if err != nil {
			return nil, errors.New("CVE search response could not be read")
		}
		if int64(len(body)) > c.maxBytes {
			return nil, fmt.Errorf("CVE search response exceeded the %d byte limit", c.maxBytes)
		}
		return &fetchedRecord{status: response.StatusCode, body: body}, nil
	})
	if err != nil {
		return "", err
	}
	if fetched.status == http.StatusForbidden {
		return "", errors.New("CVE search rate limited by NVD (5 requests per 30 seconds without API key); use a focused query or add an NVD API key")
	}
	if fetched.status != http.StatusOK {
		return "", fmt.Errorf("CVE search is unavailable: NVD returned HTTP %d", fetched.status)
	}

	// Parse and transform response
	output, err := parseNVDResponse(fetched.body, in.Results)
	if err != nil {
		return "", err
	}

	// Render to JSON
	rendered, err := json.Marshal(output)
	if err != nil {
		return "", errors.New("CVE search result could not be encoded")
	}

	// Cache the rendered output
	c.mu.Lock()
	if len(c.cache) >= cveSearchCacheEntries {
		for key, cached := range c.cache {
			if !now.Before(cached.expiresAt) {
				delete(c.cache, key)
			}
		}
		if len(c.cache) >= cveSearchCacheEntries {
			for key := range c.cache {
				delete(c.cache, key)
				break
			}
		}
	}
	c.cache[cacheKey] = cveSearchEntry{body: string(rendered), expiresAt: c.now().Add(c.ttl)}
	c.mu.Unlock()

	return string(rendered), nil
}

func buildCacheKey(in cveSearchInput) string {
	var parts []string
	if in.Keyword != "" {
		parts = append(parts, "kw:"+strings.ToLower(strings.TrimSpace(in.Keyword)))
	}
	if in.CPE != "" {
		parts = append(parts, "cpe:"+strings.ToLower(strings.TrimSpace(in.CPE)))
	}
	if in.Severity != "" {
		parts = append(parts, "sev:"+strings.ToUpper(strings.TrimSpace(in.Severity)))
	}
	results := in.Results
	if results <= 0 || results > 50 {
		results = 10
	}
	parts = append(parts, fmt.Sprintf("res:%d", results))
	return strings.Join(parts, "|")
}

func buildSearchURL(baseURL string, in cveSearchInput) string {
	params := url.Values{}
	if kw := strings.TrimSpace(in.Keyword); kw != "" {
		params.Set("keywordSearch", kw)
	}
	if cpe := strings.TrimSpace(in.CPE); cpe != "" {
		params.Set("virtualMatchString", cpe)
	}
	if sev := strings.TrimSpace(in.Severity); sev != "" {
		params.Set("cvssV3Severity", strings.ToUpper(sev))
	}
	results := in.Results
	if results <= 0 || results > 50 {
		results = 10
	}
	params.Set("resultsPerPage", fmt.Sprintf("%d", results))
	params.Set("startIndex", "0")
	return baseURL + "?" + params.Encode()
}

func parseNVDResponse(body []byte, maxResults int) (cveSearchOutput, error) {
	var nvdResp struct {
		ResultsPerPage int `json:"resultsPerPage"`
		TotalResults   int `json:"totalResults"`
		Vulnerabilities []struct {
			CVE struct {
				ID          string `json:"id"`
				Descriptions []struct {
					Lang  string `json:"lang"`
					Value string `json:"value"`
				} `json:"descriptions"`
				Metrics struct {
					CvssMetricV31 []struct {
						CvssData struct {
							BaseScore    float64 `json:"baseScore"`
							VectorString string  `json:"vectorString"`
							BaseSeverity string  `json:"baseSeverity"`
						} `json:"cvssData"`
					} `json:"cvssMetricV31"`
				} `json:"metrics"`
				Published    string `json:"published"`
				LastModified string `json:"lastModified"`
				References   []struct {
					URL string `json:"url"`
				} `json:"references"`
				VulnStatus string `json:"vulnStatus"`
			} `json:"cve"`
		} `json:"vulnerabilities"`
	}

	if err := json.Unmarshal(body, &nvdResp); err != nil {
		return cveSearchOutput{}, errors.New("CVE search returned invalid JSON")
	}

	if maxResults <= 0 || maxResults > 50 {
		maxResults = 10
	}

	var results []cveSearchResultItem
	for i, vuln := range nvdResp.Vulnerabilities {
		if i >= maxResults {
			break
		}
		cve := vuln.CVE

		// Get English description
		desc := ""
		for _, d := range cve.Descriptions {
			if strings.EqualFold(d.Lang, "en") {
				desc = d.Value
				break
			}
		}
		if desc == "" && len(cve.Descriptions) > 0 {
			desc = cve.Descriptions[0].Value
		}
		// Cap description at 300 chars
		if len(desc) > 300 {
			desc = desc[:300] + "..."
		}

		// Get CVSS v3.1 metrics
		var cvssScore float64
		var cvssVector string
		var severity string
		if len(cve.Metrics.CvssMetricV31) > 0 {
			cvss := cve.Metrics.CvssMetricV31[0].CvssData
			cvssScore = cvss.BaseScore
			cvssVector = cvss.VectorString
			severity = cvss.BaseSeverity
		}

		// Get up to 2 references
		refs := make([]string, 0, 2)
		for j, r := range cve.References {
			if j >= 2 {
				break
			}
			refs = append(refs, r.URL)
		}

		results = append(results, cveSearchResultItem{
			CVEID:       cve.ID,
			Description: desc,
			CVSSScore:   cvssScore,
			CVSSVector:  cvssVector,
			Severity:    severity,
			Published:   cve.Published,
			References:  refs,
		})
	}

	output := cveSearchOutput{
		Total:    nvdResp.TotalResults,
		Returned: len(results),
		Results:  results,
	}

	// Check byte cap and truncate if needed
	rendered, _ := json.Marshal(output)
	if len(rendered) > cveSearchMaxRenderedBytes {
		// Truncate results array
		output.Truncated = true
		for len(results) > 0 {
			output.Results = results
			rendered, _ = json.Marshal(output)
			if len(rendered) <= cveSearchMaxRenderedBytes {
				break
			}
			results = results[:len(results)-1]
		}
		if len(results) == 0 {
			// Even empty results exceed cap (shouldn't happen but be safe)
			output.Results = []cveSearchResultItem{}
			output.Returned = 0
		}
	}

	return output, nil
}

func (t *ToolSet) cveSearch() actool.CoreTool {
	return cveSearchToolVia(defaultCVESearchClient(), t.proxyAddr, t.proxyCACert, t.kevChecker)
}

func cveSearchTool(client *cveSearchClient) actool.CoreTool {
	return cveSearchToolVia(client, "", "", nil)
}

func cveSearchToolVia(client *cveSearchClient, proxy, caCert string, kevChecker KEVChecker) actool.CoreTool {
	return readTool("cve_search", "Search NVD API 2.0 by keyword or CPE for CVE reconnaissance. Returns a capped list of matching CVEs with CVSS scores, descriptions, references, and KEV (exploited-in-the-wild) flags. Rate-limited without an API key (5 requests per 30 seconds) — prefer one focused query over many. Results are reference material, not proof a target is affected; pair with cve_lookup for the full record of a specific CVE. Does not send target hosts, URLs, IP addresses, or asset data to NVD (only the search terms).", obj(map[string]any{
		"keyword":  str("free-text search, e.g. \"Apache Struts 2.5\""),
		"cpe":      str("CPE match string, e.g. \"cpe:2.3:a:apache:struts:2.5:*\""),
		"severity": str("one of CRITICAL, HIGH, MEDIUM, LOW"),
		"results":  intp("maximum results to return (default 10, max 50)"),
	}, "keyword", "cpe"), func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
		var input cveSearchInput
		if err := json.Unmarshal(in, &input); err != nil {
			return framedCVESearchError(errors.New("invalid CVE search input")), nil
		}
		// Validation: at least one of keyword/cpe required
		if strings.TrimSpace(input.Keyword) == "" && strings.TrimSpace(input.CPE) == "" {
			return framedCVESearchError(errors.New("at least one of keyword or cpe is required")), nil
		}
		// Validation: results range (0 means default 10)
		if input.Results > 50 {
			return framedCVESearchError(errors.New("results must be between 1 and 50")), nil
		}
		record, err := client.search(ctx, input, proxy, caCert)
		if err != nil {
			return framedCVESearchError(err), nil
		}
		// Enrich with KEV flags if checker is available
		if kevChecker != nil {
			record = enrichCVESearchWithKEV(ctx, record, kevChecker)
		}
		env := newDataEnvelope()
		return cveSearchResult(env, record), nil
	})
}

// enrichCVESearchWithKEV parses the search result JSON, adds KEV flags, and re-marshals.
// If parsing fails, returns the original record unchanged (fail-open).
func enrichCVESearchWithKEV(ctx context.Context, record string, kevChecker KEVChecker) string {
	var output cveSearchOutput
	if err := json.Unmarshal([]byte(record), &output); err != nil {
		return record
	}
	if len(output.Results) == 0 {
		return record
	}
	cveIDs := make([]string, len(output.Results))
	for i, r := range output.Results {
		cveIDs[i] = r.CVEID
	}
	kevMap := kevChecker(ctx, cveIDs)
	changed := false
	for i := range output.Results {
		if kevMap[output.Results[i].CVEID] {
			output.Results[i].KEV = true
			changed = true
		}
	}
	if !changed {
		return record
	}
	enriched, err := json.Marshal(output)
	if err != nil {
		return record
	}
	return string(enriched)
}

func cveSearchResult(env dataEnvelope, record string) actool.Result {
	render := func(value string) string {
		return env.intro() + "\n\n" + env.wrap("cve_search", value)
	}
	if len(record) <= cveSearchMaxToolRecordBytes {
		if rendered := render(record); len(rendered) <= cveSearchMaxRenderedBytes {
			return actool.Text(rendered)
		}
	}
	summary, _ := json.Marshal(map[string]any{
		"total_results":       0,
		"returned_results":    0,
		"record_included":     false,
		"record_byte_size":    len(record),
		"reason":              "record exceeds the safe agent output size",
	})
	return actool.Text(render(string(summary)))
}

func framedCVESearchError(err error) actool.Result {
	env := newDataEnvelope()
	return actool.Errorf(env.intro() + "\n\n" + env.wrap("cve_search_status", err.Error()))
}