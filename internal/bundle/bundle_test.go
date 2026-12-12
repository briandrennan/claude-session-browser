package bundle

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bdrennan/claude-session-browser/internal/redact"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const mainJSONL = `{"type":"user","uuid":"u1","sessionId":"s1","cwd":"/home/bob/proj","message":{"role":"user","content":"hello bob"}}` + "\n"
const agentJSONL = `{"type":"user","uuid":"b1","sessionId":"s1","message":{"role":"user","content":"brief for bob"}}` + "\n"

// source builds <dir>/projects/-home-bob-proj/s1.jsonl with a subagent and a legacy agent file.
func source(t *testing.T) (dir string, it Item) {
	dir = t.TempDir()
	proj := filepath.Join(dir, "projects", "-home-bob-proj")
	write(t, filepath.Join(proj, "s1.jsonl"), mainJSONL)
	write(t, filepath.Join(proj, "s1", "subagents", "agent-a1.jsonl"), agentJSONL)
	write(t, filepath.Join(proj, "s1", "subagents", "agent-a1.meta.json"), `{"agentType":"Explore","description":"look for bob"}`)
	write(t, filepath.Join(proj, "agent-old.jsonl"), agentJSONL)
	return dir, Item{
		ID: "s1", Source: "me", Title: "Hi bob", Project: "proj", Tags: []string{"demo"}, Note: "for class",
		SourceDir: dir, Main: filepath.Join(proj, "s1.jsonl"),
		Agents: []string{filepath.Join(proj, "s1", "subagents", "agent-a1.jsonl"), filepath.Join(proj, "agent-old.jsonl")},
	}
}

func TestExportRoundTrip(t *testing.T) {
	for _, format := range []string{"zip", "tar", "tgz"} {
		t.Run(format, func(t *testing.T) {
			_, it := source(t)
			var buf bytes.Buffer
			if err := Export(&buf, format, "bundle", t.TempDir(), []Item{it}, []Skipped{{ID: "old", Reason: "archived"}}); err != nil {
				t.Fatal(err)
			}
			f := filepath.Join(t.TempDir(), "up")
			write(t, f, buf.String())
			fh, _ := os.Open(f)
			defer fh.Close()
			dest := t.TempDir()
			res, err := Extract(fh, "bundle."+format, dest, Limits{MaxBytes: 1 << 20, MaxFiles: 100})
			if err != nil {
				t.Fatal(err)
			}
			if res.Format != format || res.Files != 5 {
				t.Fatalf("result = %+v", res)
			}
			roots, err := Layout(dest)
			if err != nil {
				t.Fatal(err)
			}
			if len(roots) != 1 || roots[0].Name != "me" {
				t.Fatalf("roots = %+v", roots)
			}
			proj := filepath.Join(roots[0].Path, "projects", "-home-bob-proj")
			if read(t, filepath.Join(proj, "s1.jsonl")) != mainJSONL {
				t.Error("main transcript changed without redaction")
			}
			if read(t, filepath.Join(proj, "s1", "subagents", "agent-a1.jsonl")) != agentJSONL {
				t.Error("subagent transcript changed")
			}
			if _, err := os.Stat(filepath.Join(proj, "agent-old.jsonl")); err != nil {
				t.Error("legacy agent file missing")
			}
			m, err := ReadManifest(filepath.Join(dest, "bundle", ManifestName))
			if err != nil {
				t.Fatal(err)
			}
			if len(m.Sessions) != 1 || m.Sessions[0].Tags[0] != "demo" || m.Sessions[0].Dir != "me" || len(m.Skipped) != 1 {
				t.Fatalf("manifest = %+v", m)
			}
		})
	}
}

func TestExportRedacts(t *testing.T) {
	_, it := source(t)
	rd, err := redact.New(redact.Spec{Notes: true, Titles: true, Rules: []redact.Rule{{Find: "bob", Replace: "user"}}})
	if err != nil {
		t.Fatal(err)
	}
	it.Redactor = rd
	var buf bytes.Buffer
	if err := Export(&buf, "zip", "b", t.TempDir(), []Item{it}, nil); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if strings.Contains(f.Name, "bob") {
			t.Errorf("path not rewritten: %s", f.Name)
		}
		rc, _ := f.Open()
		var b bytes.Buffer
		_, _ = b.ReadFrom(rc)
		rc.Close()
		if strings.Contains(b.String(), "bob") || strings.Contains(b.String(), "for class") {
			t.Errorf("%s still has redacted text:\n%s", f.Name, b.String())
		}
		if strings.HasSuffix(f.Name, ManifestName) && (strings.Contains(b.String(), "demo") || !strings.Contains(b.String(), "[redacted")) {
			t.Errorf("manifest kept tags or title:\n%s", b.String())
		}
	}
}

func zipOf(t *testing.T, entries map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func tarOf(t *testing.T, gz bool, hs ...tar.Header) []byte {
	var buf bytes.Buffer
	var tw *tar.Writer
	var zw *gzip.Writer
	if gz {
		zw = gzip.NewWriter(&buf)
		tw = tar.NewWriter(zw)
	} else {
		tw = tar.NewWriter(&buf)
	}
	for _, h := range hs {
		body := strings.Repeat("x", int(h.Size))
		h.ModTime = time.Now()
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	if zw != nil {
		_ = zw.Close()
	}
	return buf.Bytes()
}

func extract(t *testing.T, data []byte, lim Limits) (string, Result, error) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "up")
	write(t, f, string(data))
	fh, _ := os.Open(f)
	defer fh.Close()
	dest := filepath.Join(t.TempDir(), "dest")
	res, err := Extract(fh, "up", dest, lim)
	return dest, res, err
}

func TestExtractRejectsUnsafePaths(t *testing.T) {
	for _, name := range []string{"../evil.jsonl", "a/../../evil.jsonl", "/etc/evil.jsonl", `..\evil.jsonl`, "C:/evil.jsonl"} {
		if _, _, err := extract(t, zipOf(t, map[string]string{name: "{}"}), Limits{}); err == nil {
			t.Errorf("zip entry %q accepted", name)
		}
		if _, _, err := extract(t, tarOf(t, false, tar.Header{Name: name, Typeflag: tar.TypeReg, Size: 2, Mode: 0o644}), Limits{}); err == nil {
			t.Errorf("tar entry %q accepted", name)
		}
	}
}

func TestExtractSkipsLinksAndOtherFiles(t *testing.T) {
	data := tarOf(t, true,
		tar.Header{Name: "p/projects/x/link.jsonl", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		tar.Header{Name: "p/projects/x/hard.jsonl", Typeflag: tar.TypeLink, Linkname: "p/projects/x/s.jsonl"},
		tar.Header{Name: "p/projects/x/notes.txt", Typeflag: tar.TypeReg, Size: 3, Mode: 0o644},
		tar.Header{Name: "__MACOSX/p/._s.jsonl", Typeflag: tar.TypeReg, Size: 3, Mode: 0o644},
		tar.Header{Name: "p/projects/x/s.jsonl", Typeflag: tar.TypeReg, Size: 4, Mode: 0o644},
	)
	dest, res, err := extract(t, data, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != 1 || res.Skipped != 4 {
		t.Fatalf("result = %+v", res)
	}
	if _, err := os.Lstat(filepath.Join(dest, "p", "projects", "x", "link.jsonl")); err == nil {
		t.Error("symlink was created")
	}
}

func TestExtractLimits(t *testing.T) {
	big := tarOf(t, true, tar.Header{Name: "a.jsonl", Typeflag: tar.TypeReg, Size: 2000, Mode: 0o644})
	if _, _, err := extract(t, big, Limits{MaxBytes: 1000}); !errors.Is(err, ErrLimit) {
		t.Errorf("size limit: err = %v", err)
	}
	many := zipOf(t, map[string]string{"a.jsonl": "{}", "b.jsonl": "{}", "c.jsonl": "{}"})
	if _, _, err := extract(t, many, Limits{MaxFiles: 2}); err == nil {
		t.Error("file limit not enforced")
	}
	if _, _, err := extract(t, []byte("just text"), Limits{}); err == nil {
		t.Error("non-archive accepted")
	}
	if _, _, err := extract(t, zipOf(t, map[string]string{"readme.md": "hi"}), Limits{}); err == nil {
		t.Error("archive without transcripts accepted")
	}
}

func TestLayoutShapes(t *testing.T) {
	cases := map[string]struct {
		files []string
		want  []string // files expected under some root's projects/ folder, relative to it
	}{
		"claude dir":     {[]string{"home/.claude/projects/p/s.jsonl", "home/.claude/history.jsonl"}, []string{"p/s.jsonl"}},
		"projects only":  {[]string{"projects/p/s.jsonl"}, []string{"p/s.jsonl"}},
		"project folder": {[]string{"-home-x-app/s.jsonl", "-home-x-app/s/subagents/agent-1.jsonl", "-home-x-app/agent-old.jsonl"}, []string{"-home-x-app/s.jsonl", "-home-x-app/s/subagents/agent-1.jsonl", "-home-x-app/agent-old.jsonl"}},
		"bare file":      {[]string{"s.jsonl"}, []string{"uploaded/s.jsonl"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range c.files {
				write(t, filepath.Join(dir, f), "{}\n")
			}
			roots, err := Layout(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(roots) != 1 {
				t.Fatalf("roots = %+v", roots)
			}
			for _, w := range c.want {
				if _, err := os.Stat(filepath.Join(roots[0].Path, "projects", w)); err != nil {
					t.Errorf("missing %s under %s", w, roots[0].Path)
				}
			}
		})
	}
}
