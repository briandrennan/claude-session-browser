package discover

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func mkClaude(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "projects"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func names(rs []Root) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Name+"="+r.Origin)
	}
	return out
}

func TestRootsLinux(t *testing.T) {
	home := t.TempDir()
	mkClaude(t, filepath.Join(home, ".claude"))
	mkClaude(t, filepath.Join(home, ".claude-work"))
	mkClaude(t, filepath.Join(home, ".config", "claude"))
	os.MkdirAll(filepath.Join(home, ".claude-empty"), 0o755) // no projects/: skipped
	env := map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude-work")}
	got := Roots(Env{Home: home, User: "ann", Getenv: func(k string) string { return env[k] }})
	want := []string{"ann-work=linux", "ann=linux", "ann-config=linux"}
	if !reflect.DeepEqual(names(got), want) {
		t.Fatalf("got %v, want %v", names(got), want)
	}
}

func TestRootsWSL(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home", "ann")
	mount := filepath.Join(root, "mnt") + "/"
	winHome := filepath.Join(mount, "c", "Users", "Ann Smith")
	mkClaude(t, filepath.Join(home, ".claude"))
	mkClaude(t, filepath.Join(winHome, ".claude"))
	mkClaude(t, filepath.Join(winHome, ".claude-personal"))
	// ~/.claude-win links to the Windows profile's .claude: listed once, as the Linux path.
	if err := os.Symlink(filepath.Join(winHome, ".claude"), filepath.Join(home, ".claude-win")); err != nil {
		t.Fatal(err)
	}
	e := Env{
		Home: home, User: "ann", Getenv: func(string) string { return "" }, WSL: true, Mount: mount,
		WinEnv: func() (map[string]string, error) {
			return map[string]string{"USERPROFILE": `C:\Users\Ann Smith`, "USERNAME": "Ann Smith"}, nil
		},
		WinToLinux: func(p string) string { return driveToMount(p, mount) },
	}
	got := names(Roots(e))
	want := []string{"ann=linux", "ann-win=linux", "Ann_Smith@windows-personal=windows"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	// Without interop, readable profiles under <mount>/c/Users are scanned instead.
	os.Remove(filepath.Join(home, ".claude-win"))
	mkClaude(t, filepath.Join(mount, "c", "Users", "Public", ".claude"))
	e.WinEnv = func() (map[string]string, error) { return nil, errors.New("interop disabled") }
	got = names(Roots(e))
	want = []string{"ann=linux", "Ann_Smith@windows=windows", "Ann_Smith@windows-personal=windows"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fallback: got %v, want %v", got, want)
	}
}

func TestParseWinEnv(t *testing.T) {
	got := parseWinEnv("C:\\Users\\ann?ann?%CLAUDE_CONFIG_DIR%\r\n")
	want := map[string]string{"USERPROFILE": `C:\Users\ann`, "USERNAME": "ann"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestDriveToMount(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\ann`:     "/mnt/c/Users/ann",
		`d:\`:              "/mnt/d",
		`\\server\share\x`: "",
		`relative\path`:    "",
	} {
		if got := driveToMount(in, "/mnt/"); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestUserNameFallsBackToUSERNAME(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"USER": "ann", "USERNAME": "Ann"}, "ann"},
		{map[string]string{"USERNAME": "Ann"}, "Ann"},
		{map[string]string{}, ""},
	}
	for _, c := range cases {
		if got := userName(func(k string) string { return c.env[k] }); got != c.want {
			t.Errorf("userName(%v) = %q, want %q", c.env, got, c.want)
		}
	}
}
