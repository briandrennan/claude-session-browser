// Package redact rewrites Claude Code transcripts for sharing. Redaction is as light or as
// heavy as the Spec asks: nothing (a verbatim copy), single categories of content (prompts,
// responses, thinking, tool input/output, injected context, titles), find/replace rules,
// edits to individual user prompts, or Strict, the metrics-only allowlist that `csb export
// -redact` uses.
package redact

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
)

// Spec says what to redact. The zero value redacts nothing.
type Spec struct {
	// Strict keeps only metrics and structure (an allowlist, so fields added by future
	// Claude Code versions are dropped too): usage, models, tool names, skills, subagent
	// types/descriptions, file paths and titles. It implies every content category below
	// except Titles.
	Strict bool `json:"strict,omitempty"`

	Prompts    bool `json:"prompts,omitempty"`    // what the person typed (also its copies in queue and last-prompt lines), pasted images, slash-command arguments
	Responses  bool `json:"responses,omitempty"`  // Claude's text replies, and the task prompts it writes for subagents
	Thinking   bool `json:"thinking,omitempty"`   // extended thinking blocks
	ToolInput  bool `json:"toolInput,omitempty"`  // tool call arguments (keeps skill, subagent type, description and file_path)
	ToolOutput bool `json:"toolOutput,omitempty"` // tool results and command output
	Context    bool `json:"context,omitempty"`    // injected context: attachments, system reminders, memory files, hook output, compaction summaries
	Titles     bool `json:"titles,omitempty"`     // session titles and summaries
	Notes      bool `json:"notes,omitempty"`      // this browser's tags and notes (left out of the export manifest)

	Rules       []Rule       `json:"rules,omitempty"`
	PromptEdits []PromptEdit `json:"promptEdits,omitempty"`
}

// Rule is a find/replace applied to text. Scope "prompts" touches only what the person
// typed; "all" (the default) touches every text value: prompts, responses, tool input and
// output, context, titles, paths and the cwd (so it can anonymise usernames and paths).
type Rule struct {
	Find       string `json:"find"`
	Replace    string `json:"replace"`
	Regex      bool   `json:"regex,omitempty"`
	IgnoreCase bool   `json:"ignoreCase,omitempty"`
	WholeWord  bool   `json:"wholeWord,omitempty"`
	Scope      string `json:"scope,omitempty"` // "all" (default) or "prompts"
}

// PromptEdit replaces the text of one user prompt (by its line uuid). Remove replaces it
// with a marker instead. Verbatim copies of the original prompt elsewhere in the session
// (queue lines, snapshots, subagent briefs that quote it) are replaced too.
type PromptEdit struct {
	UUID   string `json:"uuid"`
	Text   string `json:"text"`
	Remove bool   `json:"remove,omitempty"`
}

// RemovedPrompt is the text a removed prompt is replaced with.
const RemovedPrompt = "[prompt removed]"

// Active reports whether the spec changes anything.
func (s Spec) Active() bool {
	return s.Strict || s.Prompts || s.Responses || s.Thinking || s.ToolInput || s.ToolOutput || s.Context || s.Titles ||
		len(s.Rules) > 0 || len(s.PromptEdits) > 0
}

// Categories names the content categories the spec redacts, for manifests.
func (s Spec) Categories() []string {
	var out []string
	for _, c := range []struct {
		on   bool
		name string
	}{
		{s.Strict, "strict"}, {s.Prompts, "prompts"}, {s.Responses, "responses"}, {s.Thinking, "thinking"},
		{s.ToolInput, "tool-input"}, {s.ToolOutput, "tool-output"}, {s.Context, "context"}, {s.Titles, "titles"}, {s.Notes, "notes"},
	} {
		if c.on {
			out = append(out, c.name)
		}
	}
	return out
}

type compiledRule struct {
	re      *regexp.Regexp
	repl    string
	prompts bool // scope "prompts"
}

// Stats counts what a Redactor changed.
type Stats struct {
	RuleMatches  []int `json:"ruleMatches"`  // per rule, in Spec order
	PromptEdits  int   `json:"promptEdits"`  // prompt lines rewritten by an edit
	LinesChanged int   `json:"linesChanged"` // transcript lines rewritten
	LinesDropped int   `json:"linesDropped"` // lines removed (unparseable, or not kept by Strict)
}

// Redactor applies one Spec. It is not safe for concurrent use.
type Redactor struct {
	spec  Spec
	rules []compiledRule
	edits map[string]PromptEdit
	subs  []sub // original prompt text -> replacement, longest first
	stats Stats
}

type sub struct{ old, new string }

// New validates and compiles a spec.
func New(spec Spec) (*Redactor, error) {
	r := &Redactor{spec: spec, edits: map[string]PromptEdit{}}
	if spec.Strict {
		r.spec.Prompts, r.spec.Responses, r.spec.Thinking = true, true, true
		r.spec.ToolInput, r.spec.ToolOutput, r.spec.Context = true, true, true
	}
	for i, ru := range spec.Rules {
		if ru.Find == "" {
			return nil, fmt.Errorf("rule %d: find is empty", i+1)
		}
		pat := ru.Find
		if !ru.Regex {
			pat = regexp.QuoteMeta(pat)
		}
		if ru.WholeWord {
			pat = `\b(?:` + pat + `)\b`
		}
		if ru.IgnoreCase {
			pat = `(?i)` + pat
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, fmt.Errorf("rule %d (%q): %v", i+1, ru.Find, err)
		}
		if re.MatchString("") {
			return nil, fmt.Errorf("rule %d (%q) matches empty text", i+1, ru.Find)
		}
		switch ru.Scope {
		case "", "all", "prompts":
		default:
			return nil, fmt.Errorf("rule %d: scope must be all or prompts, not %q", i+1, ru.Scope)
		}
		repl := ru.Replace
		if !ru.Regex {
			repl = strings.ReplaceAll(repl, "$", "$$")
		}
		r.rules = append(r.rules, compiledRule{re: re, repl: repl, prompts: ru.Scope == "prompts"})
	}
	for _, e := range spec.PromptEdits {
		if e.UUID == "" {
			return nil, fmt.Errorf("prompt edit without uuid")
		}
		r.edits[e.UUID] = e
	}
	r.stats.RuleMatches = make([]int, len(r.rules))
	return r, nil
}

// Spec returns the spec as given to New.
func (r *Redactor) Spec() Spec { return r.spec }

// Active reports whether the redactor changes anything.
func (r *Redactor) Active() bool { return r.spec.Active() }

// Stats returns what has been changed so far.
func (r *Redactor) Stats() Stats {
	s := r.stats
	s.RuleMatches = append([]int(nil), r.stats.RuleMatches...)
	return s
}

// PrepareEdits reads a session's main transcript to learn the original text of each edited
// prompt, so that verbatim copies of it elsewhere are replaced too. Call it before Stream.
func (r *Redactor) PrepareEdits(main io.Reader) error {
	if len(r.edits) == 0 {
		return nil
	}
	ps, err := ListPrompts(main)
	if err != nil {
		return err
	}
	r.subs = nil
	for _, p := range ps {
		if e, ok := r.edits[p.UUID]; ok && p.Text != "" {
			r.subs = append(r.subs, sub{p.Text, editText(e)})
		}
	}
	sort.SliceStable(r.subs, func(i, j int) bool { return len(r.subs[i].old) > len(r.subs[j].old) })
	return nil
}

func editText(e PromptEdit) string {
	if e.Remove {
		return RemovedPrompt
	}
	return e.Text
}

// Text redacts a free-standing text value such as a title or project name: Titles
// replaces it with a placeholder, then the "all" rules and prompt edits apply.
func (r *Redactor) Text(s string, title bool) string {
	if title && r.spec.Titles && s != "" {
		return placeholder(s)
	}
	return r.applyAll(s)
}

// PathSegment applies the "all" rules to one segment of an archive path (such as the
// encoded project folder name), keeping it a single valid segment.
func (r *Redactor) PathSegment(s string) string {
	out := r.applyAll(s)
	out = strings.NewReplacer("/", "-", "\\", "-", "\x00", "").Replace(out)
	if out == "" || out == "." || out == ".." {
		return s
	}
	return out
}

// Stream copies a transcript (JSONL) from in to out, redacting each line. agent marks a
// subagent transcript, whose "user" text is the brief Claude wrote, not a person's prompt.
func (r *Redactor) Stream(in io.Reader, out io.Writer, agent bool) (int64, error) {
	br := bufio.NewReaderSize(in, 1<<20)
	bw := bufio.NewWriterSize(out, 1<<20)
	var n int64
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			b := r.line(line, agent)
			if b != nil {
				k, werr := bw.Write(b)
				n += int64(k)
				if werr != nil {
					return n, werr
				}
			}
		}
		if err == io.EOF {
			return n, bw.Flush()
		}
		if err != nil {
			return n, err
		}
	}
}

// JSONFile redacts a JSON document (a subagent's .meta.json): the "all" rules and prompt
// edits apply to its text values; Responses redacts the description Claude wrote.
func (r *Redactor) JSONFile(in io.Reader, out io.Writer) error {
	b, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	if !r.Active() {
		_, err = out.Write(b)
		return err
	}
	var v any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return nil // unparseable: leave it out rather than leak it
	}
	c := &change{}
	if m, ok := v.(map[string]any); ok && r.spec.Strict {
		// Same allowlist as transcripts: agent type and description only.
		kept := map[string]any{}
		for _, k := range []string{"agentType", "subagent_type", "description", "toolUseId", "parentToolUseId"} {
			if x, ok := m[k]; ok {
				kept[k] = x
			}
		}
		v = kept
	}
	v = r.walkAll(v, "", c)
	return encode(out, v)
}

func encode(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// line redacts one transcript line; nil drops it.
func (r *Redactor) line(raw []byte, agent bool) []byte {
	if !r.Active() {
		return raw
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return raw
	}
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(trimmed))
	d.UseNumber()
	if d.Decode(&m) != nil {
		r.stats.LinesDropped++
		return nil // a partial or corrupt line could carry anything
	}
	c := &change{}
	if r.spec.Strict {
		typ, _ := m["type"].(string)
		if !strictTypes[typ] {
			r.stats.LinesDropped++
			return nil
		}
		m = strictLine(m)
		c.changed = true
	} else {
		r.categories(m, agent, c)
	}
	if r.spec.Titles {
		for _, k := range []string{"aiTitle", "customTitle", "summary"} {
			if s, ok := m[k].(string); ok && s != "" {
				m[k] = placeholder(s)
				c.changed = true
			}
		}
	}
	out := r.walkAll(m, "", c)
	if !c.changed {
		return raw
	}
	r.stats.LinesChanged++
	var buf bytes.Buffer
	if encode(&buf, out) != nil {
		r.stats.LinesDropped++
		return nil
	}
	return buf.Bytes()
}

type change struct{ changed bool }

// categories applies the category switches (non-strict mode) to one line in place.
func (r *Redactor) categories(m map[string]any, agent bool, c *change) {
	sp := r.spec
	typ, _ := m["type"].(string)
	isMeta, _ := m["isMeta"].(bool)
	compact, _ := m["isCompactSummary"].(bool)
	uuid, _ := m["uuid"].(string)
	set := func(obj map[string]any, k string, v any) {
		obj[k] = v
		c.changed = true
	}

	switch typ {
	case "queue-operation":
		// The prompt as queued, before it became a user line.
		if s, ok := m["content"].(string); ok && s != "" {
			if sp.Prompts {
				set(m, "content", placeholder(s))
			} else if ns := r.promptRules(s); ns != s {
				set(m, "content", ns)
			}
		}
	case "last-prompt":
		if s, ok := m["lastPrompt"].(string); ok && s != "" {
			switch {
			case sp.Prompts:
				set(m, "lastPrompt", placeholder(s))
			default:
				ns := r.editPrefix(s)
				if ns = r.promptRules(ns); ns != s {
					set(m, "lastPrompt", ns)
				}
			}
		}
	case "attachment":
		if att, ok := m["attachment"].(map[string]any); ok && sp.Context {
			set(m, "attachment", map[string]any{"type": att["type"]})
		}
		if _, ok := m["rendered"]; ok && sp.Context {
			delete(m, "rendered")
			c.changed = true
		}
	case "system":
		if sp.Context {
			for _, k := range []string{"content", "hookInfos", "hookErrors", "hookAdditionalContext", "stopReason"} {
				if v, ok := m[k]; ok {
					set(m, k, redactAny(v))
				}
			}
		}
	}

	if tur, ok := m["toolUseResult"]; ok && sp.ToolOutput {
		kept := map[string]any{}
		if t, ok := tur.(map[string]any); ok && t["agentId"] != nil {
			kept["agentId"] = t["agentId"] // keeps subagents linked to their Agent call
		}
		set(m, "toolUseResult", kept)
	}

	msg, ok := m["message"].(map[string]any)
	if !ok {
		return
	}
	// Top-level content (system lines) was handled above; here it is message content.
	switch typ {
	case "user":
		kind := "prompt"
		switch {
		case compact || isMeta:
			kind = "context"
		case agent:
			kind = "brief"
		}
		switch content := msg["content"].(type) {
		case string:
			if ns := r.userText(content, kind, uuid, true, c); ns != content {
				set(msg, "content", ns)
			}
		case []any:
			first := true
			blocks := make([]any, 0, len(content))
			for _, raw := range content {
				b, ok := raw.(map[string]any)
				if !ok {
					blocks = append(blocks, raw)
					continue
				}
				switch b["type"] {
				case "tool_result":
					if sp.ToolOutput {
						set(b, "content", placeholder(compactJSON(b["content"])))
					}
				case "text":
					s, _ := b["text"].(string)
					edited := r.edits[uuid]
					if kind == "prompt" && !first && edited.UUID != "" && !sp.Prompts && isPromptText(s) {
						c.changed = true
						continue // the edit replaced the whole prompt; drop its other text blocks
					}
					ns := r.userText(s, kind, uuid, first, c)
					if kind == "prompt" && isPromptText(s) {
						first = false
					}
					if ns != s {
						set(b, "text", ns)
					}
				case "image", "document":
					if kind == "prompt" && sp.Prompts || kind == "brief" && sp.Responses || kind == "context" && sp.Context {
						b = map[string]any{"type": "text", "text": fmt.Sprintf("[redacted %s]", b["type"])}
						c.changed = true
					}
				}
				blocks = append(blocks, b)
			}
			msg["content"] = blocks
		}
	case "assistant":
		content, ok := msg["content"].([]any)
		if !ok {
			if s, ok := msg["content"].(string); ok && sp.Responses {
				set(msg, "content", placeholder(s))
			}
			return
		}
		for _, raw := range content {
			b, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			switch b["type"] {
			case "text":
				if s, _ := b["text"].(string); sp.Responses && s != "" {
					set(b, "text", placeholder(s))
				}
			case "thinking":
				if sp.Thinking {
					set(b, "thinking", "")
					delete(b, "signature")
				}
			case "redacted_thinking":
				if sp.Thinking {
					set(b, "data", "")
				}
			case "tool_use", "server_tool_use":
				if sp.ToolInput {
					set(b, "input", redactInput(b["input"]))
				}
			case "web_search_tool_result", "web_fetch_tool_result", "code_execution_tool_result", "mcp_tool_result":
				if sp.ToolOutput {
					set(b, "content", placeholder(compactJSON(b["content"])))
				}
			}
		}
	}
}

// userText redacts the text of a user line. kind is "prompt" (typed by the person),
// "brief" (a subagent's task, written by Claude) or "context" (injected).
func (r *Redactor) userText(s, kind, uuid string, first bool, c *change) string {
	sp := r.spec
	switch kind {
	case "context":
		if sp.Context {
			return placeholder(s)
		}
		return s
	case "brief":
		if sp.Responses {
			return placeholder(s)
		}
		return s
	}
	t := strings.TrimSpace(s)
	switch {
	case strings.Contains(t, "<command-name>"):
		if sp.Prompts {
			return placeholder(s) // keeps the command name, drops its arguments
		}
		return r.promptRules(s)
	case strings.HasPrefix(t, "<bash-input>"):
		if sp.Prompts {
			return placeholder(s)
		}
		return r.promptRules(s)
	case reOutputTag.MatchString(t) && strings.HasPrefix(t, "<"):
		if sp.ToolOutput {
			return placeholder(s)
		}
		return s
	case strings.HasPrefix(t, "[Request interrupted"):
		return s
	case strings.HasPrefix(t, "<task-notification>") || strings.HasPrefix(t, "<agent-message") || strings.HasPrefix(t, "Base directory for this skill:"):
		if sp.Context {
			return placeholder(s)
		}
		return s
	}
	// A typed prompt, possibly carrying injected <system-reminder> blocks.
	reminders := reReminder.FindAllString(s, -1)
	clean := strings.TrimSpace(reReminder.ReplaceAllString(s, ""))
	if clean == "" { // reminders only: injected context
		if sp.Context {
			return placeholder(s)
		}
		return s
	}
	if sp.Context && len(reminders) > 0 {
		for i, rm := range reminders {
			reminders[i] = "<system-reminder>" + placeholder(rm) + "</system-reminder>"
		}
	}
	text := clean
	if e, ok := r.edits[uuid]; ok && first {
		text = editText(e)
		r.stats.PromptEdits++
		c.changed = true
	}
	if sp.Prompts {
		text = placeholder(text)
	} else {
		text = r.promptRules(text)
	}
	if text == clean && !(sp.Context && len(reminders) > 0) {
		return s // unchanged: keep the original layout
	}
	if len(reminders) == 0 {
		return text
	}
	return text + "\n\n" + strings.Join(reminders, "\n")
}

// isPromptText reports whether a user text block is typed prompt text (not a command,
// command output, interruption or injected context).
func isPromptText(s string) bool {
	t := strings.TrimSpace(s)
	if strings.Contains(t, "<command-name>") || strings.HasPrefix(t, "<") || strings.HasPrefix(t, "[Request interrupted") ||
		strings.HasPrefix(t, "Base directory for this skill:") {
		return false
	}
	return strings.TrimSpace(reReminder.ReplaceAllString(s, "")) != ""
}

// editPrefix rewrites a clipped copy of a prompt ("first words…") whose original was edited.
func (r *Redactor) editPrefix(s string) string {
	if len(r.subs) == 0 {
		return s
	}
	stem := strings.TrimSuffix(s, "…")
	for _, sb := range r.subs {
		if stem != "" && strings.HasPrefix(sb.old, stem) {
			if len(sb.new) <= len(stem) || stem == s {
				return sb.new
			}
			return clipRunes(sb.new, len([]rune(stem))) + "…"
		}
	}
	return s
}

func clipRunes(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n])
}

// promptRules applies the prompt-scoped rules.
func (r *Redactor) promptRules(s string) string {
	for i, ru := range r.rules {
		if ru.prompts {
			s = r.apply(i, s)
		}
	}
	return s
}

// applyAll applies prompt-edit substitutions and the "all"-scoped rules.
func (r *Redactor) applyAll(s string) string {
	if s == "" {
		return s
	}
	for _, sb := range r.subs {
		if sb.old != sb.new && strings.Contains(s, sb.old) {
			s = strings.ReplaceAll(s, sb.old, sb.new)
		}
	}
	for i, ru := range r.rules {
		if !ru.prompts {
			s = r.apply(i, s)
		}
	}
	return s
}

func (r *Redactor) apply(i int, s string) string {
	ru := r.rules[i]
	locs := ru.re.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return s
	}
	r.stats.RuleMatches[i] += len(locs)
	return ru.re.ReplaceAllString(s, ru.repl)
}

// Keys whose values are identifiers, timestamps or encoded data rather than text; rules
// never touch them.
var structuralKeys = map[string]bool{
	"uuid": true, "parentUuid": true, "leafUuid": true, "logicalParentUuid": true, "sessionId": true, "id": true,
	"tool_use_id": true, "toolUseID": true, "toolUseId": true, "sourceToolUseID": true, "parentToolUseId": true,
	"type": true, "timestamp": true, "signature": true, "model": true, "requestId": true, "agentId": true,
	"promptId": true, "turnPromptId": true, "turnAttributionKey": true, "messageId": true, "data": true,
	"media_type": true, "version": true, "role": true, "stop_reason": true, "subtype": true, "userType": true,
	"entrypoint": true, "operation": true, "level": true, "speed": true, "service_tier": true, "inference_geo": true,
}

// walkAll applies the "all" rules and prompt-edit substitutions to every text value.
func (r *Redactor) walkAll(v any, key string, c *change) any {
	if len(r.subs) == 0 && !r.hasAllRules() {
		return v
	}
	switch x := v.(type) {
	case string:
		if structuralKeys[key] {
			return x
		}
		if ns := r.applyAll(x); ns != x {
			c.changed = true
			return ns
		}
		return x
	case map[string]any:
		for k, val := range x {
			x[k] = r.walkAll(val, k, c)
		}
		return x
	case []any:
		for i, val := range x {
			x[i] = r.walkAll(val, key, c)
		}
		return x
	}
	return v
}

func (r *Redactor) hasAllRules() bool {
	for _, ru := range r.rules {
		if !ru.prompts {
			return true
		}
	}
	return false
}

var (
	reReminder  = regexp.MustCompile(`(?s)<system-reminder>.*?</system-reminder>`)
	reOutputTag = regexp.MustCompile(`(?s)^<(local-command-stdout|local-command-stderr|bash-stdout|bash-stderr)>`)
)

// redactInput keeps a tool input's attribution keys and replaces every other value.
func redactInput(v any) any {
	src, ok := v.(map[string]any)
	if !ok {
		return map[string]any{}
	}
	out := map[string]any{}
	for k, val := range src {
		if keptInputKeys[k] {
			out[k] = val
			continue
		}
		out[k] = redactAny(val)
	}
	return out
}

// redactAny replaces a value's text with placeholders, keeping its shape.
func redactAny(v any) any {
	switch x := v.(type) {
	case string:
		if x == "" {
			return x
		}
		return placeholder(x)
	case map[string]any, []any:
		return placeholder(compactJSON(x))
	}
	return v
}

func compactJSON(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func placeholder(s string) string {
	// Keep slash commands and interruption markers: they carry no content but drive metrics.
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "<command-name>") || strings.HasPrefix(t, "[Request interrupted") {
		if i := strings.Index(t, "<command-args>"); i > 0 {
			return t[:i]
		}
		return t
	}
	if strings.HasPrefix(t, "[redacted ") && strings.HasSuffix(t, "]") || t == RemovedPrompt {
		return s
	}
	return fmt.Sprintf("[redacted %d chars]", len(s))
}

// Placeholder is the text redacted content is replaced with.
func Placeholder(s string) string { return placeholder(s) }
