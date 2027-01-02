package agent

import (
	"strings"
	"testing"
)

func TestScoreSkillsAgainstTask(t *testing.T) {
	skills := []RelevantSkill{
		{Name: "primitive-enumeration", Description: "file read via XXE LFI enumerate users homes flags privilege map"},
		{Name: "llm-sql-bot", Description: "LLM chatbot text-to-SQL prompt injection validator executor"},
		{Name: "api-recon", Description: "collect website API endpoints frontend routes"},
		{Name: "offensive-sqli", Description: "SQL injection union boolean blind time-based"},
		{Name: "unrelated", Description: "quantum tea leaves"},
	}
	task := "Windows machine with an LLM chatbot at POST /ask; find the SQL injection behind the bot and read files via the LLM file-read behavior"
	relevant := ScoreSkillsAgainstTask(skills, task)
	if len(relevant) == 0 {
		t.Fatal("no relevant skills scored")
	}
	found := map[string]bool{}
	for _, r := range relevant {
		found[r.Name] = true
	}
	if !found["llm-sql-bot"] {
		t.Fatalf("llm-sql-bot not surfaced: %+v", relevant)
	}
	if found["unrelated"] {
		t.Fatal("zero-overlap skill surfaced")
	}
}

func TestSkillIndexBlockWithRelevant(t *testing.T) {
	names := []string{"zskill", "primitive-enumeration", "askill"}
	relevant := []RelevantSkill{
		{Name: "primitive-enumeration", Description: "systematic enumeration through read primitives"},
	}
	block := SkillIndexBlockWithRelevant(names, relevant)
	if !strings.Contains(block, "**Skills for this task**") {
		t.Fatal("relevant header missing")
	}
	if !strings.Contains(block, "primitive-enumeration: systematic enumeration") {
		t.Fatalf("relevant skill description missing: %s", block)
	}
	if !strings.Contains(block, "Other installed skills") {
		t.Fatal("names-only tail missing")
	}
	// Empty relevant → legacy behavior (names only).
	legacy := SkillIndexBlockWithRelevant(names, nil)
	if strings.Contains(legacy, "**Skills for this task**") {
		t.Fatal("legacy block should not have the relevant header")
	}
	if !strings.Contains(legacy, "primitive-enumeration") {
		t.Fatal("legacy block missing names")
	}
	// No names → empty.
	if SkillIndexBlockWithRelevant(nil, relevant) != "" {
		t.Fatal("no names should give empty block")
	}
}
