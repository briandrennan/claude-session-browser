package sessions

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Claude Code deletes transcripts after cleanupPeriodDays (30 by default), but
// keeps the prompt history (<source>/history.jsonl) and, for older versions,
// per-project sessions-index.json files. Sessions known only from those are
// listed as archived: prompts and timing, but no responses, usage or cost.

const historyGap = time.Hour // splits history lines without a sessionId into sessions

// ArchivedModel is the model name on an archived session's activity points:
// the real model was only recorded in the deleted transcript.
const ArchivedModel = "(archived)"

type historyLine struct {
	Display   string `json:"display"`
	Timestamp int64  `json:"timestamp"`
	Project   string `json:"project"`
	SessionID string `json:"sessionId"`
}

type sessionsIndex struct {
	Entries []struct {
		SessionID   string    `json:"sessionId"`
		FirstPrompt string    `json:"firstPrompt"`
		Summary     string    `json:"summary"`
		Created     time.Time `json:"created"`
		Modified    time.Time `json:"modified"`
		GitBranch   string    `json:"gitBranch"`
		ProjectPath string    `json:"projectPath"`
		IsSidechain bool      `json:"isSidechain"`
	} `json:"entries"`
}

// archiveFiles lists the files archived sessions of a source are built from.
func archiveFiles(root string) []string {
	return append([]string{filepath.Join(root, "history.jsonl")}, indexFiles(root)...)
}

func indexFiles(root string) []string {
	files, _ := filepath.Glob(filepath.Join(root, "projects", "*", "sessions-index.json"))
	return files
}

// loadArchived returns archived entries for sessions of one source, keyed by
// "<source>/<id>", skipping ids that still have a transcript (live).
func loadArchived(source, root string, live map[string]bool) map[string]*entry {
	byID := map[string]*entry{}
	get := func(id string) *entry {
		a := byID[id]
		if a == nil {
			a = &entry{source: source, summary: Summary{ID: id, Source: source, Archived: true}}
			byID[id] = a
		}
		return a
	}

	var lines []historyLine
	if f, err := os.Open(filepath.Join(root, "history.jsonl")); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			var l historyLine
			if json.Unmarshal(sc.Bytes(), &l) == nil && l.Timestamp > 0 {
				lines = append(lines, l)
			}
		}
		f.Close()
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Timestamp < lines[j].Timestamp })
	lastAnon := map[string]struct {
		id string
		t  time.Time
	}{}
	for i, l := range lines {
		t := time.UnixMilli(l.Timestamp).UTC()
		id := l.SessionID
		if id == "" {
			// No session id (older Claude Code): group by project and idle gap.
			prev, ok := lastAnon[l.Project]
			if !ok || t.Sub(prev.t) > historyGap {
				h := sha1.Sum([]byte(source + "\x00" + l.Project + "\x00" + t.String()))
				prev.id = "history-" + hex.EncodeToString(h[:8])
			}
			prev.t = t
			lastAnon[l.Project] = prev
			id = prev.id
		}
		if live[id] {
			continue
		}
		a := get(id)
		s := &a.summary
		if s.Cwd == "" {
			s.Cwd = l.Project
		}
		text := strings.TrimSpace(l.Display)
		a.prompts = append(a.prompts, Event{UUID: id + "-" + strconv.Itoa(i), Time: t, Actor: "user", Kind: "prompt", Text: clip(text, maxText), Truncated: len(text) > maxText})
		widen(&s.Start, &s.End, t)
		s.UserPrompts++
		// Prefer the first real prompt over leading slash commands like /model.
		if text != "" && (s.FirstPrompt == "" || strings.HasPrefix(s.FirstPrompt, "/") && !strings.HasPrefix(text, "/")) {
			s.FirstPrompt = clip(text, 300)
		}
	}

	// sessions-index.json: titles, branches and real start/end times.
	for _, f := range indexFiles(root) {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var ix sessionsIndex
		if json.Unmarshal(b, &ix) != nil {
			continue
		}
		for _, e := range ix.Entries {
			if e.SessionID == "" || e.IsSidechain || live[e.SessionID] {
				continue
			}
			s := &get(e.SessionID).summary
			if e.ProjectPath != "" {
				s.Cwd = e.ProjectPath
			}
			if !e.Created.IsZero() && (s.Start.IsZero() || e.Created.Before(s.Start)) {
				s.Start = e.Created
			}
			if e.Modified.After(s.End) {
				s.End = e.Modified
			}
			s.GitBranch = e.GitBranch
			if e.Summary != "" && !strings.HasPrefix(e.Summary, "API Error") {
				s.Title = e.Summary
			}
			if s.FirstPrompt == "" && e.FirstPrompt != "No prompt" {
				s.FirstPrompt = e.FirstPrompt
			}
		}
	}

	out := map[string]*entry{}
	for id, a := range byID {
		s := &a.summary
		if s.Start.IsZero() || (s.Title == "" && onlyCommands(a.prompts)) {
			continue // e.g. a session that only ran /resume or /permissions
		}
		if s.End.IsZero() {
			s.End = s.Start
		}
		if s.Title == "" {
			s.Title = titleFrom(s.FirstPrompt)
		}
		s.Project = projectName(s.Cwd)
		// Gaps of idleGap or more between prompts are breaks, not activity.
		s.ActiveSeconds = activeSeconds(a.prompts, idleGap)
		s.Models, s.Skills, s.Tags = []string{}, []string{}, []string{}
		// One zero-usage point per prompt puts the session on the usage timeline
		// (session counts) without inventing tokens or cost.
		a.raw = make([]UsagePoint, len(a.prompts))
		for i, ev := range a.prompts {
			a.raw[i] = UsagePoint{Time: ev.Time, Model: ArchivedModel, Actor: "main"}
		}
		out[source+"/"+id] = a
	}
	return out
}

func onlyCommands(ev []Event) bool {
	for _, e := range ev {
		if !strings.HasPrefix(e.Text, "/") {
			return false
		}
	}
	return true
}

func archivedDetail(e *entry) *Detail {
	s := e.summary
	d := &Detail{
		Summary: s,
		Main:    AgentInfo{ID: "main", Type: "main thread", Description: s.Title, Start: s.Start, End: s.End, Models: []string{}},
		Events:  append([]Event(nil), e.prompts...),
	}
	d.normalize()
	return d
}
