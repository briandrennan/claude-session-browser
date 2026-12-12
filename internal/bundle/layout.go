package bundle

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Root is one folder laid out like ~/.claude (it holds projects/<project>/<session>.jsonl),
// ready to be indexed as a source.
type Root struct {
	Name string // derived from the folder name; "" when the upload itself is the root
	Path string // absolute
}

// LooseDir is the root that transcripts found outside any projects/ folder are moved to.
const LooseDir = "_loose"

// Layout finds the source roots in an unpacked upload. Uploads come in many shapes: a
// whole ~/.claude folder, just projects/, a single project folder, a bare <id>.jsonl with
// or without its <id>/subagents folder, or a csb export (<bundle>/<source>/projects/…).
// Transcripts that are not already under a projects/ folder are moved into
// <dir>/_loose/projects/<project>/, keeping their subagent files beside them.
func Layout(dir string) ([]Root, error) {
	var mains []string // relative, slash-separated
	roots := map[string]bool{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		parts := strings.Split(rel, "/")
		// <root>/projects/<project>/<file>.jsonl
		if n := len(parts); n >= 3 && parts[n-3] == "projects" {
			roots[strings.Join(parts[:n-3], "/")] = true
			return nil
		}
		if under(parts, "subagents") || strings.HasPrefix(parts[len(parts)-1], "agent-") || parts[len(parts)-1] == "history.jsonl" {
			return nil // moved with their session, below
		}
		mains = append(mains, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Loose transcripts: <parent>/<id>.jsonl (+ <parent>/<id>/, <parent>/agent-*.jsonl).
	for _, rel := range mains {
		parts := strings.Split(rel, "/")
		if inRoot(parts, roots) {
			continue
		}
		project := "uploaded"
		if len(parts) >= 2 {
			project = parts[len(parts)-2]
		}
		srcDir := filepath.Join(dir, filepath.FromSlash(strings.Join(parts[:len(parts)-1], "/")))
		dstDir := filepath.Join(dir, LooseDir, "projects", project)
		if err := os.MkdirAll(dstDir, 0o700); err != nil {
			return nil, err
		}
		base := parts[len(parts)-1]
		stem := strings.TrimSuffix(base, ".jsonl")
		if err := moveNew(filepath.Join(srcDir, base), filepath.Join(dstDir, base)); err != nil {
			return nil, err
		}
		if fi, err := os.Stat(filepath.Join(srcDir, stem)); err == nil && fi.IsDir() {
			if err := moveNew(filepath.Join(srcDir, stem), filepath.Join(dstDir, stem)); err != nil {
				return nil, err
			}
		}
		legacy, _ := filepath.Glob(filepath.Join(srcDir, "agent-*.jsonl"))
		for _, f := range legacy {
			if err := moveNew(f, filepath.Join(dstDir, filepath.Base(f))); err != nil {
				return nil, err
			}
		}
		roots[LooseDir] = true
	}
	var out []Root
	for r := range roots {
		name := filepath.Base(filepath.FromSlash(r))
		if r == "" {
			name = ""
		} else if r == LooseDir {
			name = "loose"
		}
		out = append(out, Root{Name: name, Path: filepath.Join(dir, filepath.FromSlash(r))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func under(parts []string, dir string) bool {
	for _, p := range parts[:len(parts)-1] {
		if p == dir {
			return true
		}
	}
	return false
}

func inRoot(parts []string, roots map[string]bool) bool {
	for i := range parts {
		if roots[strings.Join(parts[:i], "/")] && i < len(parts) && parts[i] == "projects" {
			return true
		}
	}
	return false
}

// moveNew renames src to dst, choosing a free name when dst exists.
func moveNew(src, dst string) error {
	if _, err := os.Lstat(src); err != nil {
		return nil // already moved with an earlier session
	}
	target := dst
	for i := 2; ; i++ {
		if _, err := os.Lstat(target); os.IsNotExist(err) {
			break
		}
		ext := filepath.Ext(dst)
		target = strings.TrimSuffix(dst, ext) + "-" + strconv.Itoa(i) + ext
	}
	return os.Rename(src, target)
}
