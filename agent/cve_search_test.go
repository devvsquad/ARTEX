package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/artex/intercept"
)

const searchFixture = `{
  "resultsPerPage": 2,
  "totalResults": 2,
  "vulnerabilities": [
    {
      "cve": {
        "id": "CVE-2025-12345",
        "descriptions": [
          {"lang": "en", "value": "A critical vulnerability in Apache Struts 2.5 allows remote code execution."},
          {"lang": "es", "value": "Una vulnerabilidad crítica en Apache Struts 2.5 permite ejecución remota de código."}
        ],
        "metrics": {
          "cvssMetricV31": [
            {
              "cvssData": {
                "baseScore": 9.8,
                "vectorString": "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H",
                "baseSeverity": "CRITICAL"
              }
            }
          ]
        },
        "published": "2025-01-15T10:00:00.000Z",
        "lastModified": "2025-01-16T12:00:00.000Z",
        "references": [
          {"url": "https://example.com/advisory1"},
          {"url": "https://example.com/advisory2"},
          {"url": "https://example.com/advisory3"}
        ],
        "vulnStatus": "Analyzed"
      }
    },
    {
      "cve": {
        "id": "CVE-2025-67890",
        "descriptions": [
          {"lang": "en", "value": "A high severity vulnerability in Spring Framework 5.3 allows privilege escalation."}
        ],
        "metrics": {
          "cvssMetricV31": [
            {
              "cvssData": {
                "baseScore": 7.5,
                "vectorString": "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:N/A:N",
                "baseSeverity": "HIGH"
              }
            }
          ]
        },
        "published": "2025-02-20T08:00:00.000Z",
        "lastModified": "2025-02-21T10:00:00.000Z",
        "references": [
          {"url": "https://example.com/advisory4"}
        ],
        "vulnStatus": "Analyzed"
      }
    }
  ]
}`

const emptySearchFixture = `{
  "resultsPerPage": 0,
  "totalResults": 0,
  "vulnerabilities": []
}`

var largeSearchFixture string

func init() {
	var vulns []string
	for i := 0; i < 50; i++ {
		vulns = append(vulns, fmt.Sprintf(`{
      "cve": {
        "id": "CVE-2025-%05d",
        "descriptions": [{"lang": "en", "value": "%s"}],
        "metrics": {
          "cvssMetricV31": [
            {
              "cvssData": {
                "baseScore": 9.8,
                "vectorString": "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H",
                "baseSeverity": "CRITICAL"
              }
            }
          ]
        },
        "published": "2025-01-15T10:00:00.000Z",
        "lastModified": "2025-01-16T12:00:00.000Z",
        "references": [{"url": "https://example.com/advisory%d"}, {"url": "https://example.com/advisory%d"}],
        "vulnStatus": "Analyzed"
      }
    }`, i, strings.Repeat("x", 500), i, i+1))
	}
	largeSearchFixture = `{
  "resultsPerPage": 50,
  "totalResults": 50,
  "vulnerabilities": [
` + strings.Join(vulns, ",") + "\n  ]\n}"
}

func TestCVESearchInputValidation(t *testing.T) {
	client := newCVESearchClient(nil, "http://localhost", 1024, time.Minute)
	tool := cveSearchTool(client)

	tests := []struct {
		name       string
		input      string
		wantSubstr string
	}{
		{
			name:       "no keyword or cpe",
			input:      `{"severity":"CRITICAL"}`,
			wantSubstr: "at least one of keyword or cpe is required",
		},
		{
			name:       "empty keyword and cpe",
			input:      `{"keyword":"", "cpe":""}`,
			wantSubstr: "at least one of keyword or cpe is required",
		},
		{
			name:       "results too high",
			input:      `{"keyword":"test", "results":51}`,
			wantSubstr: "results must be between 1 and 50",
		},
		{
			name:       "results zero defaults to 10",
			input:      `{"keyword":"test", "results":0}`,
			wantSubstr: "field=cve_search",
		},
		{
			name:       "results negative defaults to 10",
			input:      `{"keyword":"test", "results":-1}`,
			wantSubstr: "field=cve_search",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result, err := tool.Call(context.Background(), json.RawMessage(tc.input), nil)
			if err != nil {
				t.Fatal(err)
			}
			text := result.Flatten()
			if !strings.Contains(text, tc.wantSubstr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantSubstr, text)
			}
		})
	}
}

func TestCVESearchHappyPath(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// Check query params
		q := r.URL.Query()
		if q.Get("keywordSearch") != "Apache Struts" {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		if q.Get("resultsPerPage") != "10" {
			http.Error(w, "bad resultsPerPage", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(searchFixture))
	}))
	defer server.Close()

	client := newCVESearchClient(server.Client(), server.URL, 1<<20, time.Minute)
	tool := cveSearchTool(client)

	result, err := tool.Call(context.Background(), json.RawMessage(`{"keyword":"Apache Struts", "results":10}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := result.Flatten()

	// Check for expected fields in output
	if !strings.Contains(text, "field=cve_search") {
		t.Fatalf("missing data envelope field: %q", text)
	}
	if !strings.Contains(text, "CVE-2025-12345") {
		t.Fatalf("missing CVE ID: %q", text)
	}
	if !strings.Contains(text, "CVE-2025-67890") {
		t.Fatalf("missing second CVE ID: %q", text)
	}
	if !strings.Contains(text, "CRITICAL") {
		t.Fatalf("missing severity: %q", text)
	}
	if !strings.Contains(text, "9.8") {
		t.Fatalf("missing CVSS score: %q", text)
	}
	if !strings.Contains(text, "Apache Struts") {
		t.Fatalf("missing description: %q", text)
	}
	if !strings.Contains(text, "example.com/advisory1") {
		t.Fatalf("missing reference: %q", text)
	}
	if !strings.Contains(text, "example.com/advisory2") {
		t.Fatalf("missing second reference: %q", text)
	}
	// Should only have 2 references per CVE (capped at 2)
	if strings.Contains(text, "example.com/advisory3") {
		t.Fatalf("should cap references at 2: %q", text)
	}

	if requests.Load() != 1 {
		t.Fatalf("upstream requests = %d, want 1", requests.Load())
	}
}

func TestCVESearchZeroResults(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(emptySearchFixture))
	}))
	defer server.Close()

	client := newCVESearchClient(server.Client(), server.URL, 1<<20, time.Minute)
	tool := cveSearchTool(client)

	result, err := tool.Call(context.Background(), json.RawMessage(`{"keyword":"nonexistent"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := result.Flatten()

	if !strings.Contains(text, "field=cve_search") {
		t.Fatalf("missing data envelope: %q", text)
	}
	if !strings.Contains(text, `"total":0`) {
		t.Fatalf("expected total=0: %q", text)
	}
	if !strings.Contains(text, `"returned":0`) {
		t.Fatalf("expected returned=0: %q", text)
	}
	// results field is omitted when empty due to omitempty
	if strings.Contains(text, `"results":`) {
		t.Fatalf("expected results field omitted when empty: %q", text)
	}
	if strings.Contains(text, "error") || strings.Contains(text, "Error") {
		t.Fatalf("zero results should not be an error: %q", text)
	}

	if requests.Load() != 1 {
		t.Fatalf("upstream requests = %d, want 1", requests.Load())
	}
}

func TestCVESearchRateLimit403(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("Rate limited"))
	}))
	defer server.Close()

	client := newCVESearchClient(server.Client(), server.URL, 1<<20, time.Minute)
	tool := cveSearchTool(client)

	result, err := tool.Call(context.Background(), json.RawMessage(`{"keyword":"test"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := result.Flatten()

	if !strings.Contains(text, "rate limited") && !strings.Contains(text, "Rate limited") {
		t.Fatalf("expected rate limit error: %q", text)
	}
	if !strings.Contains(text, "5 requests per 30 seconds") {
		t.Fatalf("expected rate limit hint: %q", text)
	}

	if requests.Load() != 1 {
		t.Fatalf("upstream requests = %d, want 1", requests.Load())
	}
}

func TestCVESearchCache(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(searchFixture))
	}))
	defer server.Close()

	client := newCVESearchClient(server.Client(), server.URL, 1<<20, time.Minute)
	tool := cveSearchTool(client)

	// First call
	result, err := tool.Call(context.Background(), json.RawMessage(`{"keyword":"Apache Struts"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = result.Flatten()

	// Second call with same input
	result, err = tool.Call(context.Background(), json.RawMessage(`{"keyword":"Apache Struts"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = result.Flatten()

	if requests.Load() != 1 {
		t.Fatalf("upstream requests = %d, want cached second lookup", requests.Load())
	}
}

func TestCVESearchByteCapTruncation(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(largeSearchFixture))
	}))
	defer server.Close()

	client := newCVESearchClient(server.Client(), server.URL, int64(len(largeSearchFixture)+1), time.Minute)
	tool := cveSearchTool(client)

	result, err := tool.Call(context.Background(), json.RawMessage(`{"keyword":"test", "results":50}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := result.Flatten()

	// Large records should return a summary with record_included=false (per cve_lookup pattern)
	if !strings.Contains(text, `"record_included":false`) {
		t.Fatalf("expected record_included=false for large record: %q", text)
	}
	if !strings.Contains(text, "record exceeds the safe agent output size") {
		t.Fatalf("expected size exceeded reason: %q", text)
	}
	if !strings.Contains(text, "[[END_ARTEX_DATA nonce=") {
		t.Fatalf("expected data envelope: %q", text)
	}
}

func TestCVESearchWithCPE(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		q := r.URL.Query()
		if q.Get("virtualMatchString") != "cpe:2.3:a:apache:struts:2.5:*" {
			http.Error(w, "bad CPE", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(searchFixture))
	}))
	defer server.Close()

	client := newCVESearchClient(server.Client(), server.URL, 1<<20, time.Minute)
	tool := cveSearchTool(client)

	result, err := tool.Call(context.Background(), json.RawMessage(`{"cpe":"cpe:2.3:a:apache:struts:2.5:*"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := result.Flatten()

	if !strings.Contains(text, "CVE-2025-12345") {
		t.Fatalf("missing CVE ID: %q", text)
	}

	if requests.Load() != 1 {
		t.Fatalf("upstream requests = %d, want 1", requests.Load())
	}
}

func TestCVESearchWithSeverity(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		q := r.URL.Query()
		if q.Get("cvssV3Severity") != "CRITICAL" {
			http.Error(w, "bad severity", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(searchFixture))
	}))
	defer server.Close()

	client := newCVESearchClient(server.Client(), server.URL, 1<<20, time.Minute)
	tool := cveSearchTool(client)

	result, err := tool.Call(context.Background(), json.RawMessage(`{"keyword":"test", "severity":"CRITICAL"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := result.Flatten()

	if !strings.Contains(text, "CVE-2025-12345") {
		t.Fatalf("missing CVE ID: %q", text)
	}

	if requests.Load() != 1 {
		t.Fatalf("upstream requests = %d, want 1", requests.Load())
	}
}

func TestCVESearchHonorsTaskTargetPolicy(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(searchFixture))
	}))
	defer server.Close()

	client := newCVESearchClient(server.Client(), server.URL, 1<<20, time.Minute)
	ctx := intercept.WithTargetScope(context.Background(), intercept.TargetScope{Enabled: func() bool { return true }})

	result, err := cveSearchTool(client).Call(ctx, json.RawMessage(`{"keyword":"test"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := result.Flatten()

	if !strings.Contains(text, "task target policy") {
		t.Fatalf("expected task target policy refusal: %q", text)
	}
	if requests.Load() != 0 {
		t.Fatal("CVE record was fetched before the task target policy allowed the origin")
	}
}

func TestCVESearchRechecksTargetPolicyBeforeReturningWarmCache(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(searchFixture))
	}))
	defer server.Close()

	client := newCVESearchClient(server.Client(), server.URL, 1<<20, time.Minute)
	tool := cveSearchTool(client)

	// Initial successful lookup
	result, err := tool.Call(context.Background(), json.RawMessage(`{"keyword":"test"}`), nil)
	if err != nil {
		t.Fatalf("initial lookup error = %v", err)
	}
	_ = result.Flatten()

	// Now with blocked target policy
	ctx := intercept.WithTargetScope(context.Background(), intercept.TargetScope{Enabled: func() bool { return true }})
	result, err = tool.Call(ctx, json.RawMessage(`{"keyword":"test"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := result.Flatten()

	if !strings.Contains(text, "task target policy") {
		t.Fatalf("warm-cache lookup error = %q, want task target policy refusal", text)
	}
	if requests.Load() != 1 {
		t.Fatalf("upstream requests = %d, want only initial allowed fetch", requests.Load())
	}
}
func TestCVESearchKEVEnrichment(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(searchFixture))
	}))
	defer server.Close()

	client := newCVESearchClient(server.Client(), server.URL, 1<<20, time.Minute)
	input := json.RawMessage(`{"keyword":"Apache Struts"}`)

	t.Run("checker wired: KEV member flagged, others omitted", func(t *testing.T) {
		kev := func(ctx context.Context, ids []string) map[string]bool {
			return map[string]bool{"CVE-2025-12345": true}
		}
		tool := cveSearchToolVia(client, "", "", kev)
		result, err := tool.Call(context.Background(), input, nil)
		if err != nil {
			t.Fatal(err)
		}
		text := result.Flatten()
		if strings.Count(text, `"kev":true`) != 1 {
			t.Fatalf("want exactly one kev:true flag: %q", text)
		}
		// omitempty: non-member results carry no kev field at all.
		if strings.Contains(text, `"kev":false`) {
			t.Fatalf("non-members must not carry a kev field: %q", text)
		}
	})

	t.Run("checker reports none: no kev flags", func(t *testing.T) {
		kev := func(ctx context.Context, ids []string) map[string]bool { return map[string]bool{} }
		tool := cveSearchToolVia(client, "", "", kev)
		result, err := tool.Call(context.Background(), input, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(result.Flatten(), `"kev"`) {
			t.Fatalf("no member, so no kev flag expected: %q", result.Flatten())
		}
	})

	t.Run("checker error: fail-open, search still answers", func(t *testing.T) {
		kev := func(ctx context.Context, ids []string) map[string]bool { return nil }
		tool := cveSearchToolVia(client, "", "", kev)
		result, err := tool.Call(context.Background(), input, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(result.Flatten(), "CVE-2025-12345") {
			t.Fatalf("results lost when the checker fails: %q", result.Flatten())
		}
	})
}
