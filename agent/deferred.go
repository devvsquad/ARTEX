package agent

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
)

// deferredSystem builds an agent's system-prompt segments and cache boundary from
// its DeferredInfo. When globally-available MCP tools are present, their names + a
// "prefer core tools" instruction render into a <available-deferred-tools> block
// placed as the LAST system-prompt segment, with DynamicBoundary set so the whole
// (session-fixed) system prompt — including the block — is cached (design doc
// §2.1 / C1). Skill-gated MCP names are NOT in this block; they surface when their
// skill loads. With no global block the system prompt is the single session-fixed
// segment; boundary 1 (== len) keeps it cacheable instead of disabling the cache
// breakpoint entirely (#809: planner/mainagent/chat rebilled the whole prompt
// every round on instances without global MCP servers).
func deferredSystem(sysText string, def DeferredInfo) (system []string, boundary int) {
	sysText += def.FindingGuidance + def.SkillIndex + def.DNSLogGuidance + def.SSRFVerificationGuidance + def.BuiltinNote
	block := actool.RenderDeferredToolsBlock(def.GlobalNames)
	if block == "" {
		s := []string{sysText}
		return s, len(s)
	}
	system = []string{sysText, block}
	boundary = len(system) // b >= len → whole system prompt cached (SDK guard)
	return system, boundary
}

// skillIndexMax bounds the names-only skill index. Skills are meant to be few and
// short-named; the bound only exists so an agent with a hundred skills cannot push
// its own instructions out of the prompt.
const skillIndexMax = 1200

// relevantSkillMax bounds how many task-relevant skills get surfaced with their
// descriptions. With 300+ shipped skills a names-only index cannot tell the
// model WHEN to load which skill — the documented failure mode (485 trace
// records, zero Skill calls) — so the index leads with the skills that match
// the task's own words.
const relevantSkillMax = 8

// RelevantSkill is one skill surfaced as task-relevant: name plus the
// description that tells the model when to load it.
type RelevantSkill struct {
	Name        string
	Description string
}

// ScoreSkillsAgainstTask ranks skills by keyword overlap between the task text
// (goal + description) and each skill's name + description. Tokens shorter than
// four letters are ignored; skills with no overlap score zero and are dropped.
// Pure function — no I/O, deterministic, unit-testable.
func ScoreSkillsAgainstTask(skills []RelevantSkill, taskText string) []RelevantSkill {
	taskTokens := map[string]bool{}
	for _, tok := range tokenizeSkillText(taskText) {
		taskTokens[tok] = true
	}
	if len(taskTokens) == 0 {
		return nil
	}
	type scored struct {
		skill RelevantSkill
		score int
	}
	var scoredSkills []scored
	for _, s := range skills {
		text := s.Name + " " + s.Description
		score := 0
		seen := map[string]bool{}
		for _, tok := range tokenizeSkillText(text) {
			if len(tok) >= 4 && taskTokens[tok] && !seen[tok] {
				score++
				seen[tok] = true
			}
		}
		if score > 0 {
			scoredSkills = append(scoredSkills, scored{s, score})
		}
	}
	sort.Slice(scoredSkills, func(i, j int) bool {
		if scoredSkills[i].score != scoredSkills[j].score {
			return scoredSkills[i].score > scoredSkills[j].score
		}
		return scoredSkills[i].skill.Name < scoredSkills[j].skill.Name
	})
	out := make([]RelevantSkill, 0, relevantSkillMax)
	for i, s := range scoredSkills {
		if i >= relevantSkillMax {
			break
		}
		out = append(out, s.skill)
	}
	return out
}

// tokenizeSkillText lowercases and splits on non-alphanumerics.
func tokenizeSkillText(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// SkillIndexBlock renders the agent's skills as a system-prompt block.
//
// The Skill tool's own description already carries the listing, but a description is
// only read once the model decides to open the tool: on a live run with 36 skills
// assigned, the agent called Skill zero times across 485 trace records while the
// listing sat unread in one tool description — a system prompt is what every turn
// looks at. Names-only keeps it to a few hundred bytes instead of duplicating the
// descriptions. Returns "" for an agent without skills, so its prompt is unchanged.
func SkillIndexBlock(names []string) string {
	return SkillIndexBlockWithRelevant(names, nil)
}

// SkillIndexBlockWithRelevant leads the index with the task-relevant skills
// (name + description, so the model knows WHEN to load each) before the
// names-only list of everything else. With 300+ shipped skills the bare name
// list cannot tell the model what a skill is for; the relevant block is what
// makes the arsenal visible.
func SkillIndexBlockWithRelevant(names []string, relevant []RelevantSkill) string {
	if len(names) == 0 {
		return ""
	}
	var b strings.Builder
	if len(relevant) > 0 {
		b.WriteString("**Skills for this task** (load with the Skill tool BEFORE probing):\n")
		for _, r := range relevant {
			desc := r.Description
			if len(desc) > 160 {
				desc = desc[:157] + "..."
			}
			b.WriteString("- " + r.Name + ": " + desc + "\n")
		}
		b.WriteString("\nOther installed skills: ")
	}
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	shown := 0
	for _, n := range sorted {
		sep := 0
		if shown > 0 {
			sep = 2 // ", "
		}
		if b.Len()+sep+len(n) > skillIndexMax {
			break
		}
		if shown > 0 {
			b.WriteString(", ")
		}
		b.WriteString(n)
		shown++
	}
	tail := ""
	if hidden := len(sorted) - shown; hidden > 0 {
		tail = fmt.Sprintf(" (+%d more, all listed in the Skill tool)", hidden)
	}
	return "\n\n**Skills available to you** — before hunting a class of weakness, invoke the matching skill with the Skill tool (`Skill {\"name\": \"<skill>\"}`) and follow its phases; where the skill and your own plan disagree, the skill wins.\n" +
		b.String() + tail
}

// seedUnlockFromHistory replays prior Skill() invocations in the conversation so
// their skill-gated MCPs are re-unlocked on a resumed session (design doc C2). The
// main agent builds a fresh session each turn; its in-memory unlock set would
// otherwise reset, leaving the model able to see a skill-revealed tool name yet
// unable to call it. No-op when unlockSkill is nil (no deferred tools).
func seedUnlockFromHistory(msgs []llm.Message, unlockSkill func(string)) {
	if unlockSkill == nil {
		return
	}
	for _, m := range msgs {
		for _, b := range m.ToolUses() {
			if b.Name != "Skill" {
				continue
			}
			var in struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(b.Input, &in) == nil && in.Name != "" {
				unlockSkill(in.Name)
			}
		}
	}
}
