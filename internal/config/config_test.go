package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bdrennan/claude-session-browser/internal/discover"
)

func TestDiscoveryMerge(t *testing.T) {
	dir := t.TempDir()
	mine := filepath.Join(dir, "home", ".claude")
	win := filepath.Join(dir, "mnt", "c", "Users", "ann", ".claude")
	extra := filepath.Join(dir, "elsewhere", ".claude")
	for _, d := range []string{mine, win, extra} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	c := &Config{Sources: []Source{{Name: "ann", Path: mine}}}
	if err := c.AddSource("ann=" + extra); err != nil {
		t.Fatal(err)
	}
	if err := c.AddSource(mine); err != nil { // already configured: ignored
		t.Fatal(err)
	}
	c.RunDiscovery([]discover.Root{
		{Name: "ann", Path: mine, Origin: "linux"}, // configured already
		{Name: "ann@windows", Path: win, Origin: "windows"},
	})
	var got []string
	for _, s := range c.AllSources() {
		got = append(got, s.Name+"="+s.Path)
	}
	want := []string{"ann=" + mine, "ann-2=" + extra, "ann@windows=" + win}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if err := c.AddSource(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing directory accepted")
	}
}
