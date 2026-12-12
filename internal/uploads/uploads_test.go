package uploads

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bdrennan/claude-session-browser/internal/bundle"
	"github.com/bdrennan/claude-session-browser/internal/config"
)

func manager(t *testing.T) *Manager {
	t.Helper()
	m, err := New(config.Uploads{Dir: t.TempDir(), TTL: time.Hour, MaxUpload: 1 << 20, MaxUnpacked: 1 << 20, MaxFiles: 100})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func exportOf(t *testing.T) []byte {
	src := t.TempDir()
	main := filepath.Join(src, "projects", "-p", "s1.jsonl")
	_ = os.MkdirAll(filepath.Dir(main), 0o755)
	_ = os.WriteFile(main, []byte(`{"type":"user","uuid":"u1","sessionId":"s1","message":{"role":"user","content":"hi"}}`+"\n"), 0o644)
	var buf bytes.Buffer
	if err := bundle.Export(&buf, "tgz", "b", t.TempDir(), []bundle.Item{{ID: "s1", Source: "alice", SourceDir: src, Main: main, Tags: []string{"demo"}, Note: "n"}}, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAddListRemove(t *testing.T) {
	m := manager(t)
	u, err := m.Add("Class Demo.tar.gz", bytes.NewReader(exportOf(t)))
	if err != nil {
		t.Fatal(err)
	}
	if u.Name != "class-demo" || len(u.Sources) != 1 || u.Sources[0] != "upload:class-demo" {
		t.Fatalf("upload = %+v", u)
	}
	srcs := m.Sources()
	if len(srcs) != 1 || !srcs[0].Ephemeral {
		t.Fatalf("sources = %+v", srcs)
	}
	if _, err := os.Stat(filepath.Join(srcs[0].Path, "projects", "-p", "s1.jsonl")); err != nil {
		t.Fatal(err)
	}
	if in := m.Session("upload:class-demo", "s1"); len(in.Tags) != 1 || in.Note != "n" {
		t.Errorf("manifest enrichment = %+v", in)
	}
	u2, err := m.Add("Class Demo.tar.gz", bytes.NewReader(exportOf(t)))
	if err != nil || u2.Name != "class-demo-2" {
		t.Fatalf("second upload = %+v, %v", u2, err)
	}
	if err := m.Remove(u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(srcs[0].Path); !os.IsNotExist(err) {
		t.Error("removed upload left files behind")
	}
	if in := m.Session("upload:class-demo", "s1"); len(in.Tags) != 0 {
		t.Error("removed upload kept its tags")
	}
	if len(m.List()) != 1 {
		t.Errorf("list = %+v", m.List())
	}
}

func TestLimitsAndFailuresLeaveNothing(t *testing.T) {
	m := manager(t)
	if _, err := m.Add("big.zip", strings.NewReader(strings.Repeat("x", 2<<20))); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Errorf("err = %v", err)
	}
	if _, err := m.Add("bad.zip", strings.NewReader("not an archive")); err == nil {
		t.Error("bad archive accepted")
	}
	entries, _ := os.ReadDir(m.run)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "u-") {
			t.Errorf("failed upload left %s", e.Name())
		}
	}
}

func TestExpiryCloseAndSweep(t *testing.T) {
	m := manager(t)
	u, err := m.Add("x.tgz", bytes.NewReader(exportOf(t)))
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.uploads[u.ID].Expires = time.Now().Add(-time.Second)
	m.mu.Unlock()
	if n := m.expire(); n != 1 || len(m.List()) != 0 {
		t.Errorf("expired %d, left %d", n, len(m.List()))
	}

	// A run folder whose heartbeat stopped is swept by the next start.
	dir := filepath.Dir(m.run)
	stale := filepath.Join(dir, "run-1-dead")
	_ = os.MkdirAll(stale, 0o700)
	old := time.Now().Add(-time.Hour)
	_ = os.WriteFile(filepath.Join(stale, heartbeatFile), nil, 0o600)
	_ = os.Chtimes(filepath.Join(stale, heartbeatFile), old, old)
	m2, err := New(m.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale run folder not swept")
	}
	if _, err := os.Stat(m.run); err != nil {
		t.Error("live run folder was swept")
	}
	m2.Close()
	if _, err := os.Stat(m2.run); !os.IsNotExist(err) {
		t.Error("Close left the run folder")
	}
}
