package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// graphqlFixture is a small introspection response: a user(id: ID!) query
// field returning a self-referential object, and a createUser(name: String!)
// mutation.
const graphqlFixture = `{
  "data": { "__schema": {
    "queryType": {"name": "Query"},
    "mutationType": {"name": "Mutation"},
    "subscriptionType": null,
    "types": [
      {"kind": "OBJECT", "name": "Query", "fields": [
        {"name": "user", "args": [{"name": "id", "type": {"kind": "NON_NULL", "name": null, "ofType": {"kind": "SCALAR", "name": "ID", "ofType": null}}}], "type": {"kind": "OBJECT", "name": "User", "ofType": null}, "isDeprecated": false},
        {"name": "health", "args": [], "type": {"kind": "SCALAR", "name": "String", "ofType": null}, "isDeprecated": false}
      ]},
      {"kind": "OBJECT", "name": "Mutation", "fields": [
        {"name": "createUser", "args": [{"name": "name", "type": {"kind": "NON_NULL", "name": null, "ofType": {"kind": "SCALAR", "name": "String", "ofType": null}}}], "type": {"kind": "OBJECT", "name": "User", "ofType": null}, "isDeprecated": false},
        {"name": "deleteUser", "args": [{"name": "user_id", "type": {"kind": "NON_NULL", "name": null, "ofType": {"kind": "SCALAR", "name": "ID", "ofType": null}}}], "type": {"kind": "SCALAR", "name": "Boolean", "ofType": null}, "isDeprecated": false}
      ]},
      {"kind": "OBJECT", "name": "User", "fields": [
        {"name": "id", "args": [], "type": {"kind": "NON_NULL", "name": null, "ofType": {"kind": "SCALAR", "name": "ID", "ofType": null}}, "isDeprecated": false},
        {"name": "name", "args": [], "type": {"kind": "SCALAR", "name": "String", "ofType": null}, "isDeprecated": false},
        {"name": "email", "args": [], "type": {"kind": "SCALAR", "name": "String", "ofType": null}, "isDeprecated": false},
        {"name": "friends", "args": [], "type": {"kind": "LIST", "name": null, "ofType": {"kind": "OBJECT", "name": "User", "ofType": null}}, "isDeprecated": false},
        {"name": "manager", "args": [], "type": {"kind": "OBJECT", "name": "User", "ofType": null}, "isDeprecated": false}
      ]}
    ]
  }}
}`

func TestGraphQLProbeAnalyze(t *testing.T) {
	tool := NewToolSet(nil, "worker").graphqlProbe()
	res, err := tool.Call(t.Context(), json.RawMessage(`{"operation":"analyze","schema_json":`+strconvQuote(graphqlFixture)+`}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := res.Flatten()

	for _, want := range []string{
		`"field":"user"`, `"field":"health"`, `"field":"createUser"`, `"field":"deleteUser"`,
		`"idor_candidate":true`, `"mutating":true`, `id: \"1\"`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("analyze output missing %s", want)
		}
	}
	// Selection must not include list/object fields (depth bound).
	if strings.Contains(text, `"query":"query { user(id: \"1\") { friends`) {
		t.Fatalf("selection includes list fields (depth bound violated)")
	}
	// Self-referential types must not recurse forever: a query with a bounded
	// selection set proves generation terminated.
	if !strings.Contains(text, `"total_root_fields":4`) {
		t.Fatalf("total_root_fields wrong: %q", text[:300])
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestGraphQLProbeAnalyzeSelfReference(t *testing.T) {
	// Self-referential type must not recurse forever.
	var blob map[string]any
	if err := json.Unmarshal([]byte(graphqlFixture), &blob); err != nil {
		t.Fatal(err)
	}
	schema := graphqlSchemaFromIntrospection(blob)
	if _, err := schema.GenerateQuery("user", "query"); err != nil {
		t.Fatalf("generate on self-referential type failed: %v", err)
	}
}

func TestGraphQLProbeGenerate(t *testing.T) {
	var blob map[string]any
	if err := json.Unmarshal([]byte(graphqlFixture), &blob); err != nil {
		t.Fatal(err)
	}
	schema := graphqlSchemaFromIntrospection(blob)

	q, err := schema.GenerateQuery("createUser", "mutation")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(q, `name: "test"`) {
		t.Fatalf("mutation arg placeholder wrong: %q", q)
	}
	if !strings.HasPrefix(q, "mutation { createUser") {
		t.Fatalf("mutation document malformed: %q", q)
	}

	if _, err := schema.GenerateQuery("nope", "query"); err == nil {
		t.Fatal("unknown field should error")
	}
}

func TestGraphQLProbeIntrospectGateAndFallback(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost {
			http.Error(w, "bad method", http.StatusMethodNotAllowed)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if q, _ := body["query"].(string); !strings.Contains(q, "__schema") {
			http.Error(w, "not introspection", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(graphqlFixture))
	}))
	defer srv.Close()

	// HTTP layer directly (no sandbox context in unit tests): the canonical
	// query is posted and the fixture comes back.
	client := &http.Client{Timeout: 5 * 1e9}
	body, err := graphqlPost(t.Context(), client, srv.URL+"/graphql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "user") {
		t.Fatal("introspection response missing schema fields")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}

	// Tool-level: without a sandbox context the network operation is refused
	// (fail-closed), while offline analyze still works.
	tool := NewToolSet(nil, "worker").graphqlProbe()
	res2, _ := tool.Call(t.Context(), json.RawMessage(`{"operation":"introspect","url":"`+srv.URL+`/graphql"}`), nil)
	if !strings.Contains(res2.Flatten(), "blocked") {
		t.Fatalf("introspect without task policy should be blocked: %q", res2.Flatten()[:200])
	}
}

func TestGraphQLProbeAnalyzeDisabled(t *testing.T) {
	tool := NewToolSet(nil, "worker").graphqlProbe()
	res, err := tool.Call(t.Context(), json.RawMessage(`{"operation":"analyze","schema_json":"{\"data\":{}}"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Flatten(), "introspection") {
		t.Fatalf("missing introspection-disabled guidance: %q", res.Flatten())
	}
}
