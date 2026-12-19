// Package export copies a person's Claude Code transcripts into a shared team
// folder (<dest>/<name>/projects/...) that the browser reads via team_dirs.
package export

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/bdrennan/claude-session-browser/internal/redact"
)

type Options struct {
	ClaudeDir string   // usually ~/.claude
	Dest      string   // team folder
	Name      string   // person's folder name inside Dest
	Redact    bool     // strip prompts, responses and tool I/O; keep structure and usage
	Exclude   []string // globs matched against project folder names (e.g. "*secret*")
}

type Report struct {
	Copied    int   `yaml:"copied"`
	Unchanged int   `yaml:"unchanged"`
	Excluded  int   `yaml:"excluded"`
	Bytes     int64 `yaml:"bytes"`
}

type manifest struct {
	Name       string    `yaml:"name"`
	Host       string    `yaml:"host"`
	ExportedAt time.Time `yaml:"exported_at"`
	Redacted   bool      `yaml:"redacted"`
	Report     Report    `yaml:"last_run"`
}

// Run copies new or changed transcript files. A file is unchanged when the
// destination's mtime equals the source's (copies are stamped with the source mtime).
func Run(o Options) (Report, error) {
	var rep Report
	if o.Name == "" || strings.ContainsAny(o.Name, `/\`) {
		return rep, fmt.Errorf("export: invalid name %q", o.Name)
	}
	src := filepath.Join(o.ClaudeDir, "projects")
	root := filepath.Join(o.Dest, o.Name)
	// Switching between redacted and full exports must rewrite every file.
	prev := readManifest(root)
	force := prev != nil && prev.Redacted != o.Redact

	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if d.IsDir() {
			if rel != "." && !strings.Contains(rel, string(filepath.Separator)) && excluded(d.Name(), o.Exclude) {
				rep.Excluded++
				return filepath.SkipDir
			}
			// Only transcripts and subagent metadata are exported (not memory/, tool-results/, …).
			if base := d.Name(); base == "memory" || base == "tool-results" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".jsonl") && !strings.HasSuffix(path, ".meta.json") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		dst := filepath.Join(root, "projects", rel)
		if di, err := os.Stat(dst); err == nil && !force && di.ModTime().Equal(info.ModTime()) {
			rep.Unchanged++
			return nil
		}
		n, err := copyFile(path, dst, o.Redact && strings.HasSuffix(path, ".jsonl"))
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		rep.Copied++
		rep.Bytes += n
		return os.Chtimes(dst, info.ModTime(), info.ModTime())
	})
	if err != nil {
		return rep, err
	}
	host, _ := os.Hostname()
	b, _ := yaml.Marshal(manifest{Name: o.Name, Host: host, ExportedAt: time.Now().UTC(), Redacted: o.Redact, Report: rep})
	return rep, os.WriteFile(filepath.Join(root, "export.yml"), b, 0o644)
}

func readManifest(root string) *manifest {
	b, err := os.ReadFile(filepath.Join(root, "export.yml"))
	if err != nil {
		return nil
	}
	var m manifest
	if yaml.Unmarshal(b, &m) != nil {
		return nil
	}
	return &m
}

func excluded(name string, globs []string) bool {
	return slices.ContainsFunc(globs, func(g string) bool { ok, _ := filepath.Match(g, name); return ok })
}

func copyFile(src, dst string, redact bool) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return 0, err
	}
	var n int64
	if redact {
		n, err = redactStream(in, out)
	} else {
		n, err = io.Copy(out, in)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return 0, err
	}
	return n, os.Rename(tmp, dst)
}

var strict = redact.Spec{Strict: true}

// redactStream writes the metrics-only (strict) redaction of a transcript.
func redactStream(r io.Reader, w io.Writer) (int64, error) {
	rd, err := redact.New(strict)
	if err != nil {
		return 0, err
	}
	return rd.Stream(r, w, false)
}
