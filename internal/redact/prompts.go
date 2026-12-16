package redact

import (
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/bdrennan/claude-session-browser/internal/jsonl"
)

// Prompt is one prompt the person typed in a session's main transcript, unclipped and
// without the <system-reminder> blocks Claude Code injects into it.
type Prompt struct {
	UUID   string    `json:"uuid"`
	Time   time.Time `json:"t"`
	Text   string    `json:"text"`
	Images int       `json:"images,omitempty"`
}

// ListPrompts returns the typed prompts of a main transcript, in order. Slash commands,
// command output, interruptions and injected context are not prompts.
func ListPrompts(r io.Reader) ([]Prompt, error) {
	var out []Prompt
	err := jsonl.Lines(r, func(line []byte) error {
		if p, ok := promptOf(line); ok {
			out = append(out, p)
		}
		return nil
	})
	return out, err
}

func promptOf(line []byte) (Prompt, bool) {
	// Cheap filter before decoding: most lines are not user lines.
	if !strings.Contains(string(line[:min(len(line), 4096)]), `"user"`) {
		return Prompt{}, false
	}
	var l struct {
		Type             string    `json:"type"`
		UUID             string    `json:"uuid"`
		Timestamp        time.Time `json:"timestamp"`
		IsMeta           bool      `json:"isMeta"`
		IsCompactSummary bool      `json:"isCompactSummary"`
		IsSidechain      bool      `json:"isSidechain"`
		Message          *struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &l) != nil || l.Type != "user" || l.IsMeta || l.IsCompactSummary || l.IsSidechain || l.Message == nil || l.UUID == "" {
		return Prompt{}, false
	}
	p := Prompt{UUID: l.UUID, Time: l.Timestamp}
	var s string
	if json.Unmarshal(l.Message.Content, &s) == nil {
		if !isPromptText(s) {
			return p, false
		}
		p.Text = strings.TrimSpace(reReminder.ReplaceAllString(s, ""))
		return p, true
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(l.Message.Content, &blocks) != nil {
		return p, false
	}
	for _, b := range blocks {
		switch b.Type {
		case "tool_result":
			return p, false
		case "text":
			// Typed text blocks together are the prompt; an edit replaces the first and drops the others.
			if isPromptText(b.Text) {
				if p.Text != "" {
					p.Text += "\n\n"
				}
				p.Text += strings.TrimSpace(reReminder.ReplaceAllString(b.Text, ""))
			}
		case "image", "document":
			p.Images++
		}
	}
	return p, p.Text != "" || p.Images > 0
}
