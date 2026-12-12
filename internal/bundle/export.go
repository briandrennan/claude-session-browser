package bundle

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/bdrennan/claude-session-browser/internal/redact"
)

// ManifestName is the file at the top of an export that describes its sessions. Uploading
// an export reads it back to restore titles, tags and notes.
const ManifestName = "csb-export.yml"

const manifestFormat = "csb-export/1"

// Manifest describes an export.
type Manifest struct {
	Format     string            `yaml:"format"`
	Generator  string            `yaml:"generator"`
	ExportedAt time.Time         `yaml:"exported_at"`
	Sessions   []ManifestSession `yaml:"sessions"`
	Skipped    []Skipped         `yaml:"skipped,omitempty"`
}

type ManifestSession struct {
	ID        string    `yaml:"id"`
	Source    string    `yaml:"source"`
	Dir       string    `yaml:"dir"`  // the session's source folder, relative to the manifest
	Path      string    `yaml:"path"` // the main transcript, relative to the manifest
	Title     string    `yaml:"title"`
	Project   string    `yaml:"project"`
	Start     time.Time `yaml:"start"`
	End       time.Time `yaml:"end"`
	Tags      []string  `yaml:"tags,omitempty"`
	Note      string    `yaml:"note,omitempty"`
	Redaction Redaction `yaml:"redaction"`
}

// Redaction summarises what was redacted from one session (never the rules' text, which
// could itself contain what was being hidden).
type Redaction struct {
	Categories  []string `yaml:"categories,omitempty"`
	Rules       int      `yaml:"rules,omitempty"`
	PromptEdits int      `yaml:"prompt_edits,omitempty"`
}

type Skipped struct {
	ID     string `yaml:"id"`
	Title  string `yaml:"title,omitempty"`
	Reason string `yaml:"reason"`
}

// Item is one session to export.
type Item struct {
	ID, Source, Title, Project string
	Start, End                 time.Time
	Tags                       []string
	Note                       string
	SourceDir                  string   // the source root (holds projects/)
	Main                       string   // main transcript
	Agents                     []string // subagent transcripts (subagents/agent-*.jsonl and legacy agent-*.jsonl)
	Redactor                   *redact.Redactor
}

// Export writes items to w as one archive: <name>/csb-export.yml plus
// <name>/<source>/projects/<project>/<id>.jsonl with each session's subagent files, so
// uploading the archive shows the same sessions again.
func Export(w io.Writer, format, name, tmpDir string, items []Item, skipped []Skipped) error {
	aw, err := NewWriter(w, format, tmpDir)
	if err != nil {
		return err
	}
	name = SafeName(name, "sessions")
	m := Manifest{Format: manifestFormat, Generator: "claude-session-browser", ExportedAt: time.Now().UTC(), Skipped: skipped}
	usedDirs := map[string]string{} // archive dir -> source
	for _, it := range items {
		rd := it.Redactor
		if rd == nil {
			rd, _ = redact.New(redact.Spec{})
		}
		dir := SafeName(it.Source, "source")
		for i := 2; usedDirs[dir] != "" && usedDirs[dir] != it.Source; i++ {
			dir = fmt.Sprintf("%s-%d", SafeName(it.Source, "source"), i)
		}
		usedDirs[dir] = it.Source

		if rd.Active() {
			f, err := os.Open(it.Main)
			if err != nil {
				return err
			}
			err = rd.PrepareEdits(f)
			f.Close()
			if err != nil {
				return err
			}
		}
		projects := filepath.Join(it.SourceDir, "projects")
		archivePath := func(file string) (string, error) {
			rel, err := filepath.Rel(projects, file)
			if err != nil || !filepath.IsLocal(rel) {
				return "", fmt.Errorf("%s is outside %s", file, projects)
			}
			parts := strings.Split(filepath.ToSlash(rel), "/")
			parts[0] = rd.PathSegment(parts[0]) // the encoded project folder can name a user or path
			return strings.Join(append([]string{name, dir, "projects"}, parts...), "/"), nil
		}
		mainPath, err := archivePath(it.Main)
		if err != nil {
			return err
		}
		if err := aw.AddFile(mainPath, it.Main, transcript(rd, false)); err != nil {
			return fmt.Errorf("%s: %w", it.ID, err)
		}
		for _, af := range it.Agents {
			p, err := archivePath(af)
			if err != nil {
				return err
			}
			if err := aw.AddFile(p, af, transcript(rd, true)); err != nil {
				return fmt.Errorf("%s: %w", it.ID, err)
			}
			meta := strings.TrimSuffix(af, ".jsonl") + ".meta.json"
			if _, err := os.Stat(meta); err == nil {
				mp, _ := archivePath(meta)
				if err := aw.AddFile(mp, meta, func(r io.Reader, w io.Writer) error { return rd.JSONFile(r, w) }); err != nil {
					return fmt.Errorf("%s: %w", it.ID, err)
				}
			}
		}

		sp := rd.Spec()
		ms := ManifestSession{
			ID: it.ID, Source: it.Source, Dir: dir, Path: strings.TrimPrefix(mainPath, name+"/"),
			Title: rd.Text(it.Title, true), Project: rd.Text(it.Project, false), Start: it.Start, End: it.End,
			Redaction: Redaction{Categories: sp.Categories(), Rules: len(sp.Rules), PromptEdits: len(sp.PromptEdits)},
		}
		if !sp.Notes {
			ms.Tags = it.Tags
			ms.Note = rd.Text(it.Note, false)
		}
		m.Sessions = append(m.Sessions, ms)
	}
	b, err := yaml.Marshal(m)
	if err != nil {
		return err
	}
	if err := aw.AddBytes(name+"/"+ManifestName, b, m.ExportedAt); err != nil {
		return err
	}
	return aw.Close()
}

func transcript(rd *redact.Redactor, agent bool) func(io.Reader, io.Writer) error {
	if !rd.Active() {
		return nil // verbatim
	}
	return func(r io.Reader, w io.Writer) error {
		_, err := rd.Stream(r, w, agent)
		return err
	}
}

// ReadManifest parses a manifest file.
func ReadManifest(path string) (*Manifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := yaml.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m.Format != manifestFormat {
		return nil, fmt.Errorf("%s: unknown format %q", path, m.Format)
	}
	return &m, nil
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// SafeName makes s usable as one file name: letters, digits, '.', '_' and '-', at most 64
// characters, never "." or "..".
func SafeName(s, fallback string) string {
	s = strings.Trim(unsafeChars.ReplaceAllString(s, "-"), "-.")
	if len(s) > 64 {
		s = strings.Trim(s[:64], "-.")
	}
	if s == "" {
		return fallback
	}
	return s
}
