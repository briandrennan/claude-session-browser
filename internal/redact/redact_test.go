package redact

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// A small transcript covering the line kinds redaction distinguishes.
var transcript = strings.Join([]string{
	`{"type":"queue-operation","operation":"enqueue","sessionId":"s1","content":"Fix the damn bug in /home/alice/app"}`,
	`{"type":"user","uuid":"u1","sessionId":"s1","cwd":"/home/alice/app","message":{"role":"user","content":"Fix the damn bug in /home/alice/app\n<system-reminder>memory: be nice</system-reminder>"}}`,
	`{"type":"assistant","uuid":"a1","sessionId":"s1","message":{"id":"m1","role":"assistant","model":"claude-x","usage":{"input_tokens":12345678901,"output_tokens":5},"content":[{"type":"thinking","thinking":"hmm damn","signature":"sig"},{"type":"text","text":"Damn, on it."},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"grep damn /home/alice/app","description":"search"}}]}}`,
	`{"type":"user","uuid":"u2","sessionId":"s1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"damn.go:1"}]},"toolUseResult":{"stdout":"damn.go:1","agentId":"ag1"}}`,
	`{"type":"user","uuid":"u3","sessionId":"s1","isMeta":true,"message":{"role":"user","content":"Contents of /home/alice/CLAUDE.md"}}`,
	`{"type":"user","uuid":"u4","sessionId":"s1","message":{"role":"user","content":"<command-name>/review</command-name><command-args>damn PR</command-args>"}}`,
	`{"type":"user","uuid":"u5","sessionId":"s1","message":{"role":"user","content":"[Request interrupted by user]"}}`,
	`{"type":"attachment","uuid":"x1","sessionId":"s1","attachment":{"type":"file","content":"secret"}}`,
	`{"type":"ai-title","sessionId":"s1","aiTitle":"Damn bug hunt"}`,
	`{"type":"last-prompt","lastPrompt":"Fix the damn bug…","sessionId":"s1"}`,
	`not json`,
}, "\n") + "\n"

func run(t *testing.T, spec Spec, in string, agent bool) (string, *Redactor) {
	t.Helper()
	r, err := New(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.PrepareEdits(strings.NewReader(in)); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := r.Stream(strings.NewReader(in), &out, agent); err != nil {
		t.Fatal(err)
	}
	return out.String(), r
}

func lines(s string) []map[string]any {
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		var m map[string]any
		d := json.NewDecoder(strings.NewReader(l))
		d.UseNumber()
		if d.Decode(&m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func TestNoRedactionIsVerbatim(t *testing.T) {
	out, _ := run(t, Spec{}, transcript, false)
	if out != transcript {
		t.Fatalf("zero spec changed the transcript:\n%s", out)
	}
}

func TestPromptsCategory(t *testing.T) {
	out, _ := run(t, Spec{Prompts: true}, transcript, false)
	ls := lines(out)
	if strings.Contains(out, "Fix the damn bug") {
		t.Errorf("prompt text survived:\n%s", out)
	}
	if !strings.Contains(out, "Damn, on it.") || !strings.Contains(out, "grep damn") {
		t.Error("responses and tool input should be kept")
	}
	if !strings.Contains(out, "<command-name>/review</command-name>") || strings.Contains(out, "damn PR") {
		t.Error("slash commands keep their name and lose their arguments")
	}
	if !strings.Contains(out, "[Request interrupted by user]") {
		t.Error("interruptions are kept")
	}
	if !strings.Contains(out, "memory: be nice") {
		t.Error("context is a separate category")
	}
	if strings.Contains(out, "not json") {
		t.Error("unparseable lines are dropped when redacting")
	}
	// Large numbers survive re-encoding exactly.
	if !strings.Contains(out, "12345678901") {
		t.Error("usage numbers were altered")
	}
	if len(ls) != 10 {
		t.Errorf("got %d lines, want 10", len(ls))
	}
}

func TestRuleScopes(t *testing.T) {
	spec := Spec{Rules: []Rule{{Find: "damn", Replace: "darn", IgnoreCase: true, WholeWord: true, Scope: "prompts"}}}
	out, r := run(t, spec, transcript, false)
	if strings.Contains(out, "Fix the damn") || !strings.Contains(out, "Fix the darn bug") {
		t.Errorf("prompt not rewritten:\n%s", out)
	}
	if !strings.Contains(out, "Damn, on it.") || !strings.Contains(out, "grep damn") {
		t.Error("a prompts-scoped rule must not touch responses or tool input")
	}
	if !strings.Contains(out, `darn PR`) {
		t.Error("slash command arguments are prompt text")
	}
	if r.Stats().RuleMatches[0] < 3 {
		t.Errorf("matches = %v", r.Stats().RuleMatches)
	}

	spec.Rules[0].Scope = "all"
	spec.Rules = append(spec.Rules, Rule{Find: "/home/alice", Replace: "/home/user"})
	out, r = run(t, spec, transcript, false)
	if strings.Contains(strings.ToLower(out), "damn ") || strings.Contains(out, "alice") {
		t.Errorf("all-scoped rules missed text:\n%s", out)
	}
	if !strings.Contains(out, `"cwd":"/home/user/app"`) {
		t.Error("cwd is text for all-scoped rules")
	}
	if !strings.Contains(out, `"signature":"sig"`) {
		t.Error("structural values are never rewritten")
	}
	if st := r.Stats(); st.RuleMatches[1] == 0 {
		t.Errorf("path rule did not count: %v", st.RuleMatches)
	}
}

func TestRegexRule(t *testing.T) {
	out, _ := run(t, Spec{Rules: []Rule{{Find: `(?i)d(a)mn`, Replace: "d${1}rn", Regex: true}}}, transcript, false)
	if strings.Contains(strings.ToLower(out), "damn") {
		t.Errorf("regex rule missed:\n%s", out)
	}
	for _, bad := range []Rule{{Find: "(", Regex: true}, {Find: "x*", Regex: true}, {Find: ""}, {Find: "a", Scope: "nope"}} {
		if _, err := New(Spec{Rules: []Rule{bad}}); err == nil {
			t.Errorf("rule %+v should be rejected", bad)
		}
	}
	// Literal replacements are not templates.
	out, _ = run(t, Spec{Rules: []Rule{{Find: "damn", Replace: "$1 dollars"}}}, transcript, false)
	if !strings.Contains(out, "Fix the $1 dollars bug") {
		t.Errorf("literal replacement expanded:\n%s", out)
	}
}

func TestPromptEdits(t *testing.T) {
	out, r := run(t, Spec{PromptEdits: []PromptEdit{{UUID: "u1", Text: "Fix the bug in the app"}}}, transcript, false)
	ls := lines(out)
	user := ls[1]["message"].(map[string]any)["content"].(string)
	if !strings.HasPrefix(user, "Fix the bug in the app") || !strings.Contains(user, "<system-reminder>memory: be nice</system-reminder>") {
		t.Errorf("edited prompt = %q", user)
	}
	if ls[0]["content"] != "Fix the bug in the app" {
		t.Errorf("queued copy = %v", ls[0]["content"])
	}
	if lp := ls[len(ls)-1]["lastPrompt"]; lp != "Fix the bug in t…" { // clipped like the original
		t.Errorf("last-prompt = %v", lp)
	}
	if r.Stats().PromptEdits != 1 {
		t.Errorf("stats = %+v", r.Stats())
	}

	// A subagent brief quoting the original prompt is rewritten through PrepareEdits.
	agent := `{"type":"user","uuid":"b1","message":{"role":"user","content":"Task: Fix the damn bug in /home/alice/app"}}` + "\n"
	rd, _ := New(Spec{PromptEdits: []PromptEdit{{UUID: "u1", Remove: true}}})
	_ = rd.PrepareEdits(strings.NewReader(transcript))
	var buf bytes.Buffer
	_, _ = rd.Stream(strings.NewReader(agent), &buf, true)
	if !strings.Contains(buf.String(), "Task: "+RemovedPrompt) {
		t.Errorf("agent copy = %s", buf.String())
	}
}

func TestCategories(t *testing.T) {
	out, _ := run(t, Spec{Thinking: true, ToolOutput: true, Context: true, Titles: true, Responses: true, ToolInput: true}, transcript, false)
	for _, gone := range []string{"hmm damn", `"sig"`, "damn.go:1", "secret", "memory: be nice", "Damn bug hunt", "Damn, on it", "grep damn", "CLAUDE.md"} {
		if strings.Contains(out, gone) {
			t.Errorf("%q survived:\n%s", gone, out)
		}
	}
	for _, kept := range []string{`"agentId":"ag1"`, `"description":"search"`, "Fix the damn bug", `"name":"Bash"`} {
		if !strings.Contains(out, kept) {
			t.Errorf("%q was lost", kept)
		}
	}
}

func TestStrict(t *testing.T) {
	out, _ := run(t, Spec{Strict: true}, transcript, false)
	for _, gone := range []string{"damn", "Damn, on", "queue-operation", "last-prompt", "secret", "stdout"} {
		if strings.Contains(out, gone) {
			t.Errorf("strict kept %q:\n%s", gone, out)
		}
	}
	if !strings.Contains(out, `"aiTitle":"Damn bug hunt"`) {
		t.Error("strict keeps titles unless Titles is set")
	}
	if !strings.Contains(out, `"usage":{"input_tokens":12345678901`) {
		t.Error("strict keeps usage")
	}
}

func TestListPrompts(t *testing.T) {
	ps, err := ListPrompts(strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 1 || ps[0].UUID != "u1" || ps[0].Text != "Fix the damn bug in /home/alice/app" {
		t.Fatalf("prompts = %+v", ps)
	}
}
