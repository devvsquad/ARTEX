package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/sandbox"
	actool "github.com/Autumn-27/norma/tool"
)

// Ported from Decepticon (github.com/BitterSecurity/Decepticon) tools/web/graphql.py,
// Apache-2.0. GraphQL introspection + query auto-generation: hand-parse the
// introspection JSON every server emits, enumerate root fields, auto-generate
// valid baseline queries (args + selection set) for IDOR / auth-bypass /
// injection testing, and walk argument types for ID-shaped IDOR candidates.
//
// Only the introspection request itself touches the network — generated
// queries are returned as text for the agent to test with batch_probe/RawHTTP.

const (
	graphqlToolName          = "graphql_probe"
	graphqlMaxResponseBytes  = 1 << 20
	graphqlTimeout           = 15 * time.Second
	graphqlMaxRenderedBytes  = 24 << 10
	graphqlMaxRootsShown     = 40
	graphqlMaxFieldsPerQuery = 25
	graphqlMaxSchemaBytes    = 1 << 20
)

var graphqlIDORArgPattern = regexp.MustCompile(`^(?:id|.*_id|.*Id|.*ID)$`)

// graphqlIntrospectionQuery is the canonical introspection query GraphQL
// servers respond to.
const graphqlIntrospectionQuery = `query IntrospectionQuery { __schema { queryType { name } mutationType { name } subscriptionType { name } types { kind name description fields(includeDeprecated: true) { name description args { name description type { ...TypeRef } defaultValue } type { ...TypeRef } isDeprecated } inputFields { name type { ...TypeRef } } enumValues(includeDeprecated: true) { name } } } } fragment TypeRef on __Type { kind name ofType { kind name ofType { kind name ofType { kind name } } } } }`

// graphqlUnwrap flattens NON_NULL/LIST wrappers into (name, isList, nonNull).
func graphqlUnwrap(typeRef map[string]any) (string, bool, bool) {
	if typeRef == nil {
		return "Unknown", false, false
	}
	nonNull, isList := false, false
	node := typeRef
	if s, _ := node["kind"].(string); s == "NON_NULL" {
		nonNull = true
		if ot, ok := node["ofType"].(map[string]any); ok {
			node = ot
		} else {
			node = map[string]any{}
		}
	}
	if s, _ := node["kind"].(string); s == "LIST" {
		isList = true
		if ot, ok := node["ofType"].(map[string]any); ok {
			node = ot
		} else {
			node = map[string]any{}
		}
		if s, _ := node["kind"].(string); s == "NON_NULL" {
			if ot, ok := node["ofType"].(map[string]any); ok {
				node = ot
			}
		}
	}
	name, _ := node["name"].(string)
	if name == "" {
		name = "Unknown"
	}
	return name, isList, nonNull
}

type graphqlField struct {
	Name        string
	Args        map[string]graphqlArg
	ReturnType  string
	IsList      bool
	Deprecated  bool
	ArgOrder    []string
}

type graphqlArg struct {
	Type    string
	IsList  bool
	NonNull bool
	Default string
}

type graphqlSchema struct {
	QueryType      string
	MutationType   string
	SubType        string
	Types          map[string]map[string]any
	IntrospectionDisabled bool
}

func graphqlSchemaFromIntrospection(data map[string]any) *graphqlSchema {
	root := data
	if d, ok := data["data"].(map[string]any); ok {
		root = d
	}
	schema, _ := root["__schema"].(map[string]any)
	if schema == nil {
		if s, ok := root["schema"].(map[string]any); ok {
			schema = s
		}
	}
	out := &graphqlSchema{Types: map[string]map[string]any{}}
	if schema == nil {
		out.IntrospectionDisabled = true
		return out
	}
	if q, ok := schema["queryType"].(map[string]any); ok {
		out.QueryType, _ = q["name"].(string)
	}
	if m, ok := schema["mutationType"].(map[string]any); ok {
		out.MutationType, _ = m["name"].(string)
	}
	if s, ok := schema["subscriptionType"].(map[string]any); ok {
		out.SubType, _ = s["name"].(string)
	}
	if types, ok := schema["types"].([]any); ok {
		for _, tv := range types {
			if tm, ok := tv.(map[string]any); ok {
				if name, ok := tm["name"].(string); ok && name != "" {
					out.Types[name] = tm
				}
			}
		}
	}
	return out
}

func (s *graphqlSchema) typeMeta(name string) map[string]any {
	return s.Types[name]
}

func (s *graphqlSchema) fieldsOf(typeName string) []graphqlField {
	t := s.typeMeta(typeName)
	out := []graphqlField{}
	fields, _ := t["fields"].([]any)
	for _, fv := range fields {
		f, ok := fv.(map[string]any)
		if !ok {
			continue
		}
		name, _ := f["name"].(string)
		ret, isList, _ := graphqlUnwrap(mustMap(f["type"]))
		fld := graphqlField{Name: name, Args: map[string]graphqlArg{}, ReturnType: ret, IsList: isList}
		if dep, ok := f["isDeprecated"].(bool); ok {
			fld.Deprecated = dep
		}
		if args, ok := f["args"].([]any); ok {
			for _, av := range args {
				am, ok := av.(map[string]any)
				if !ok {
					continue
				}
				an, _ := am["name"].(string)
				at, aList, aNN := graphqlUnwrap(mustMap(am["type"]))
				def, _ := am["defaultValue"].(string)
				fld.Args[an] = graphqlArg{Type: at, IsList: aList, NonNull: aNN, Default: def}
				fld.ArgOrder = append(fld.ArgOrder, an)
			}
		}
		out = append(out, fld)
	}
	return out
}

func mustMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func (s *graphqlSchema) queryFields() []graphqlField {
	if s.QueryType == "" {
		return nil
	}
	return s.fieldsOf(s.QueryType)
}

func (s *graphqlSchema) mutationFields() []graphqlField {
	if s.MutationType == "" {
		return nil
	}
	return s.fieldsOf(s.MutationType)
}

// graphqlMutationDenyPattern mirrors the mutating-operation flags: generated
// queries for these are only ever returned as text, never sent.
var graphqlMutationDenyPattern = regexp.MustCompile(`(?i)(delete|remove|update|create|register|reset)`)

// IDORCandidates returns Query/Mutation fields taking an id/*_id arg.
func (s *graphqlSchema) IDORCandidates() []struct {
	Kind  string
	Field graphqlField
} {
	var out []struct {
		Kind  string
		Field graphqlField
	}
	for _, pair := range []struct {
		kind   string
		fields []graphqlField
	}{{"Query", s.queryFields()}, {"Mutation", s.mutationFields()}} {
		for _, fld := range pair.fields {
			for an := range fld.Args {
				if graphqlIDORArgPattern.MatchString(an) {
					out = append(out, struct {
						Kind  string
						Field graphqlField
					}{pair.kind, fld})
					break
				}
			}
		}
	}
	return out
}

// GenerateQuery emits a minimal-but-valid query/mutation document for one
// field: stubbed args and a bounded scalar selection set.
func (s *graphqlSchema) GenerateQuery(fieldName, kind string) (string, error) {
	if kind != "query" && kind != "mutation" {
		return "", errors.New("kind must be query or mutation")
	}
	var fld *graphqlField
	if kind == "query" {
		for i := range s.queryFields() {
			if s.queryFields()[i].Name == fieldName {
				fld = &s.queryFields()[i]
			}
		}
	} else {
		for i := range s.mutationFields() {
			if s.mutationFields()[i].Name == fieldName {
				fld = &s.mutationFields()[i]
			}
		}
	}
	if fld == nil {
		return "", fmt.Errorf("no %s field named %q", kind, fieldName)
	}

	argStrs := []string{}
	for _, name := range fld.ArgOrder {
		meta := fld.Args[name]
		argStrs = append(argStrs, name+": "+s.placeholder(meta.Type, meta.IsList, meta.NonNull, 4))
	}
	selection := s.defaultSelection(fld.ReturnType, 2)

	var b strings.Builder
	b.WriteString(kind + " { " + fieldName)
	if len(argStrs) > 0 {
		b.WriteString("(" + strings.Join(argStrs, ", ") + ")")
	}
	if selection != "" {
		b.WriteString(" " + selection)
	}
	b.WriteString(" }")
	return b.String(), nil
}

func (s *graphqlSchema) placeholder(typeName string, isList, nonNull bool, depth int) string {
	if isList {
		return "[" + s.placeholder(typeName, false, false, depth-1) + "]"
	}
	switch strings.ToLower(typeName) {
	case "int", "float":
		return "1"
	case "boolean":
		return "true"
	case "id":
		return `"1"`
	case "string":
		return `"test"`
	}
	meta := s.typeMeta(typeName)
	kind, _ := meta["kind"].(string)
	switch kind {
	case "ENUM":
		if vals, ok := meta["enumValues"].([]any); ok && len(vals) > 0 {
			if vm, ok := vals[0].(map[string]any); ok {
				if n, ok := vm["name"].(string); ok && n != "" {
					return n
				}
			}
		}
		return "null"
	case "INPUT_OBJECT":
		if depth <= 0 {
			return map[bool]string{true: "{}", false: "null"}[nonNull]
		}
		var required []string
		if inFields, ok := meta["inputFields"].([]any); ok {
			for _, fv := range inFields {
				f, ok := fv.(map[string]any)
				if !ok {
					continue
				}
				ft, fList, fNN := graphqlUnwrap(mustMap(f["type"]))
				if !fNN {
					continue
				}
				fn, _ := f["name"].(string)
				required = append(required, fn+": "+s.placeholder(ft, fList, fNN, depth-1))
			}
		}
		if len(required) > 0 {
			return "{ " + strings.Join(required, ", ") + " }"
		}
		return map[bool]string{true: "{}", false: "null"}[nonNull]
	default:
		return map[bool]string{true: `"test"`, false: "null"}[nonNull]
	}
}

func (s *graphqlSchema) defaultSelection(typeName string, depth int) string {
	if depth <= 0 {
		return ""
	}
	t := s.typeMeta(typeName)
	if t == nil {
		return ""
	}
	if k, _ := t["kind"].(string); k != "OBJECT" && k != "INTERFACE" {
		return ""
	}
	builtin := map[string]bool{"String": true, "Int": true, "Float": true, "Boolean": true, "ID": true}
	picks := []string{}
	fields, _ := t["fields"].([]any)
	for i, fv := range fields {
		if i >= 8 || len(picks) >= 3 {
			break
		}
		f, ok := fv.(map[string]any)
		if !ok {
			continue
		}
		ret, isList, _ := graphqlUnwrap(mustMap(f["type"]))
		if isList {
			continue
		}
		retT := s.typeMeta(ret)
		retKind := ""
		if retT != nil {
			retKind, _ = retT["kind"].(string)
		}
		if builtin[ret] || retKind == "SCALAR" || retKind == "ENUM" {
			if n, _ := f["name"].(string); n != "" {
				picks = append(picks, n)
			}
		}
	}
	if len(picks) == 0 {
		return ""
	}
	return "{ " + strings.Join(picks, " ") + " }"
}

// ---- tool plumbing ----

type graphqlProbeInput struct {
	Operation  string `json:"operation"` // introspect | analyze | generate
	URL        string `json:"url,omitempty"`
	SchemaJSON string `json:"schema_json,omitempty"`
	Field      string `json:"field,omitempty"`
	Kind       string `json:"kind,omitempty"`
}

func (t *ToolSet) graphqlProbe() actool.CoreTool {
	return readTool(graphqlToolName,
		"GraphQL recon: POST a canonical introspection query to an endpoint, parse the schema offline, auto-generate a valid baseline query for every root field (stubbed args + bounded selection set), surface IDOR candidates (id/*_id args) and mutating operations (delete/update/create/register/reset) for targeted testing. Only the introspection request touches the network — generated queries come back as text: test them with batch_probe or RawHTTP. analyze/generate work fully offline from a previously fetched introspection blob.",
		obj(map[string]any{
			"operation":   map[string]any{"type": "string", "enum": []any{"introspect", "analyze", "generate"}, "description": "introspect (POST introspection to url), analyze (parse a schema_json blob), generate (one field's default query from schema_json)"},
			"url":         str("absolute http/https GraphQL endpoint (introspect); /graphql then / are tried when the URL has no path"),
			"schema_json": str("introspection response JSON to analyze offline (analyze/generate)"),
			"field":       str("root field name for generate"),
			"kind":        map[string]any{"type": "string", "enum": []any{"query", "mutation"}, "description": "generate: which root type the field belongs to (default: tried as query, then mutation)"},
		}, "operation"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var input graphqlProbeInput
			if err := json.Unmarshal(in, &input); err != nil {
				return actool.Errorf(graphqlToolName + ": invalid input"), nil
			}
			switch input.Operation {
			case "introspect":
				if strings.TrimSpace(input.URL) == "" {
					return actool.Errorf(graphqlToolName + ": introspect requires url"), nil
				}
				body, endpoint, err := t.graphqlIntrospect(ctx, input.URL)
				if err != nil {
					return actool.Errorf(graphqlToolName + ": " + err.Error()), nil
				}
				out := map[string]any{"endpoint": endpoint, "schema_json": string(body)}
				if rendered := t.graphqlRender(out); rendered != "" {
					return actool.Text(rendered), nil
				}
				return actool.Errorf(graphqlToolName + ": result too large — fetch it via analyze on the schema_json you keep"), nil
			case "analyze", "generate":
				if strings.TrimSpace(input.SchemaJSON) == "" {
					return actool.Errorf(graphqlToolName + ": analyze/generate require schema_json (from introspect or your own capture)"), nil
				}
				if len(input.SchemaJSON) > graphqlMaxSchemaBytes {
					return actool.Errorf(graphqlToolName + ": schema_json exceeds 1MB"), nil
				}
				var blob map[string]any
				if err := json.Unmarshal([]byte(input.SchemaJSON), &blob); err != nil {
					return actool.Errorf(graphqlToolName + ": schema_json is not valid JSON"), nil
				}
				schema := graphqlSchemaFromIntrospection(blob)
				if schema.IntrospectionDisabled {
					return actool.Errorf(graphqlToolName + ": introspection response has no __schema — introspection is likely disabled; try field-suggestion enumeration or a persisted-query probe"), nil
				}
				if input.Operation == "generate" {
					if strings.TrimSpace(input.Field) == "" {
						return actool.Errorf(graphqlToolName + ": generate requires field"), nil
					}
					kind := input.Kind
					if kind == "" {
						kind = "query"
					}
					q, err := schema.GenerateQuery(input.Field, kind)
					if err != nil && kind == "query" && input.Kind == "" {
						q, err = schema.GenerateQuery(input.Field, "mutation")
					}
					if err != nil {
						return actool.Errorf(graphqlToolName + ": " + err.Error()), nil
					}
					return actool.Text(t.graphqlRender(map[string]any{"field": input.Field, "query": q})), nil
				}
				out := t.graphqlAnalyze(schema)
				if rendered := t.graphqlRender(out); rendered != "" {
					return actool.Text(rendered), nil
				}
				return actool.Errorf(graphqlToolName + ": analysis exceeds the output cap"), nil
			default:
				return actool.Errorf(graphqlToolName + ": operation must be introspect | analyze | generate"), nil
			}
		})
}

// graphqlIntrospect POSTs the canonical introspection query. The URL is gated
// (target gate + sandbox egress) before any connection. When the URL carries
// no path, /graphql then / are tried.
func (t *ToolSet) graphqlIntrospect(ctx context.Context, rawURL string) ([]byte, string, error) {
	if res := intercept.GateRenderedURL(ctx, graphqlToolName, rawURL); res.Code != "" {
		return nil, "", fmt.Errorf("blocked by task target policy (%s): %s", res.Code, res.Reason)
	}
	pol := SandboxEgressPolicy(ctx)
	if pol == nil {
		return nil, "", errors.New("sandbox graphql_probe blocked: missing task egress policy")
	}
	if err := pol.CheckURL(ctx, rawURL); err != nil {
		return nil, "", fmt.Errorf("sandbox graphql_probe blocked: %w", err)
	}

	candidates := []string{rawURL}
	if u := rawURL; !strings.Contains(strings.SplitN(strings.SplitN(u, "?", 2)[0], "/", 4)[3], "/") {
		// No path beyond host: try /graphql and /.
		trimmed := strings.TrimRight(u, "/")
		candidates = []string{trimmed + "/graphql", trimmed + "/"}
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{Transport: transport, Timeout: graphqlTimeout}

	var lastErr error
	for _, endpoint := range candidates {
		if res := intercept.GateRenderedURL(ctx, graphqlToolName, endpoint); res.Code != "" {
			return nil, "", fmt.Errorf("blocked by task target policy (%s): %s", res.Code, res.Reason)
		}
		if err := pol.CheckURL(ctx, endpoint); err != nil {
			return nil, "", fmt.Errorf("sandbox graphql_probe blocked: %w", err)
		}
		reqCtx, cancel := context.WithTimeout(ctx, graphqlTimeout)
		body, err := graphqlPost(reqCtx, client, endpoint)
		cancel()
		if err == nil {
			return body, endpoint, nil
		}
		lastErr = err
	}
	return nil, "", lastErr
}

func graphqlPost(ctx context.Context, client *http.Client, endpoint string) ([]byte, error) {
	payload, _ := json.Marshal(map[string]any{"query": graphqlIntrospectionQuery})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("request could not be prepared")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("introspection request failed: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, graphqlMaxResponseBytes+1))
	if err != nil {
		return nil, errors.New("introspection response could not be read")
	}
	if len(body) > graphqlMaxResponseBytes {
		return nil, fmt.Errorf("introspection response exceeded %d bytes", graphqlMaxResponseBytes)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("endpoint answered HTTP %d (a 400 may mean the server rejects the canonical query — pass its own schema via analyze)", resp.StatusCode)
	}
	return body, nil
}

// graphqlAnalyze produces the bounded schema overview: roots, generated
// queries, IDOR candidates, mutating flags.
func (t *ToolSet) graphqlAnalyze(s *graphqlSchema) map[string]any {
	type rootOut struct {
		Kind      string   `json:"kind"`
		Field     string   `json:"field"`
		Query     string   `json:"query,omitempty"`
		IDOR      bool     `json:"idor_candidate,omitempty"`
		Mutating  bool     `json:"mutating,omitempty"`
		Skipped   string   `json:"skipped,omitempty"`
	}
	roots := []rootOut{}
	count := 0
	for _, pair := range []struct {
		kind   string
		fields []graphqlField
	}{{"query", s.queryFields()}, {"mutation", s.mutationFields()}, {"subscription", func() []graphqlField {
		if s.SubType == "" {
			return nil
		}
		return s.fieldsOf(s.SubType)
	}()}} {
		for _, fld := range pair.fields {
			count++
			if len(roots) >= graphqlMaxRootsShown {
				continue
			}
			ro := rootOut{Kind: pair.kind, Field: fld.Name}
			if q, err := s.GenerateQuery(fld.Name, map[bool]string{false: "query", true: "mutation"}[pair.kind == "mutation"]); err == nil {
				ro.Query = q
			} else {
				ro.Skipped = err.Error()
			}
			for an := range fld.Args {
				if graphqlIDORArgPattern.MatchString(an) {
					ro.IDOR = true
					break
				}
			}
			if pair.kind == "mutation" && graphqlMutationDenyPattern.MatchString(fld.Name) {
				ro.Mutating = true
			}
			roots = append(roots, ro)
		}
	}
	out := map[string]any{
		"query_type":      s.QueryType,
		"mutation_type":   s.MutationType,
		"total_root_fields": count,
		"roots":           roots,
	}
	idor := s.IDORCandidates()
	if len(idor) > 0 {
		names := []string{}
		for _, c := range idor {
			names = append(names, c.Kind+":"+c.Field.Name)
			if len(names) >= 15 {
				break
			}
		}
		out["idor_candidates"] = names
	}
	return out
}

// graphqlRender bounds the output through the data envelope; "" means over cap.
func (t *ToolSet) graphqlRender(value any) string {
	b, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	env := newDataEnvelope()
	rendered := env.intro() + "\n\n" + env.wrap(graphqlToolName, string(b))
	if len(rendered) > graphqlMaxRenderedBytes {
		return ""
	}
	return rendered
}

// sandboxEgressPolicyCheckExists keeps the linter honest about the import of
// sandbox for future direct-policy use (the CheckURL call above runs through
// the SandboxEgressPolicy helper).
var _ = sandbox.ErrEgressDNS
