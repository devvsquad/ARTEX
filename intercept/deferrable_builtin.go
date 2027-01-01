package intercept

import "strings"

// deferrableBuiltins are, with the ghidra_* tools, the specialised built-in tools of
// the worker whose schemas ARTEX_DEFERRED_BUILTIN_TOOLS withholds
// (agent/deferred_builtin.go). A tool that is not listed stays in sight.
var deferrableBuiltins = strSet(
	"ingest_bbot", "ingest_scan_output", "ingest_android_surface", "ingest_source_surface",
	"traffic_object_flow", "traffic_blind_diff", "traffic_ai_surface", "diff_identity",
	"cve_lookup", "cve_search", "knowledge_lookup",
	// Decepticon-ported offline reference tools: token/cookie/flow analysis
	// and the metadata catalogue name no target and run no network.
	"jwt_toolkit", "cookie_analyze", "oauth_analyze", "metadata_endpoints",
)

// DeferrableBuiltin reports whether name is a built-in tool that the worker can
// be given as a deferred one. The checks that go by the name of a tool use it to
// treat such a call through ExecuteExtraTool like a direct one.
//
// The guard skips its fallback judge for these calls, so the prefix is not enough: an
// operator can have a custom command tool called ghidra_something. noTargetTools has
// the exact names of those that ARTEX has.
func DeferrableBuiltin(name string) bool {
	return noTargetTools[name] && (deferrableBuiltins[name] || strings.HasPrefix(name, "ghidra_"))
}
