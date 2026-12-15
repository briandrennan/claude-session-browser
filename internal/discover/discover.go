// Package discover finds the Claude Code config directories (~/.claude and friends) that
// the current user can read on this machine. Under WSL it also finds the ones in the
// Windows user's profile, so sessions run from Windows and from Linux are browsed together.
package discover

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Root is one Claude Code config directory: it holds projects/ and/or history.jsonl.
type Root struct {
	Name   string // source name, e.g. "alice" or "alice@windows"
	Path   string // absolute path, as this process sees it
	Origin string // "linux" or "windows"
}

// Env abstracts the machine so discovery can be tested.
type Env struct {
	Home       string                            // the Linux user's home directory
	User       string                            // the Linux user name
	Getenv     func(string) string               // Linux environment
	WSL        bool                              // running under Windows Subsystem for Linux
	Mount      string                            // WSL automount root, e.g. "/mnt/"
	WinEnv     func() (map[string]string, error) // USERPROFILE, USERNAME, CLAUDE_CONFIG_DIR from Windows
	WinToLinux func(string) string               // C:\Users\a -> /mnt/c/Users/a; "" if it cannot be mapped
}

// System returns the Env of the running process.
func System() Env {
	home, _ := os.UserHomeDir()
	user := os.Getenv("USER")
	if user == "" {
		user = filepath.Base(home)
	}
	e := Env{Home: home, User: user, Getenv: os.Getenv}
	if runtime.GOOS == "linux" && IsWSL() {
		e.WSL = true
		e.Mount = automountRoot()
		e.WinEnv = func() (map[string]string, error) { return windowsEnv(e.Mount) }
		e.WinToLinux = func(p string) string { return winToLinux(p, e.Mount) }
	}
	return e
}

// IsWSL reports whether this Linux process runs under WSL (1 or 2).
func IsWSL() bool {
	if os.Getenv("WSL_DISTRO_NAME") != "" || os.Getenv("WSL_INTEROP") != "" {
		return true
	}
	if _, err := os.Stat("/proc/sys/fs/binfmt_misc/WSLInterop"); err == nil {
		return true
	}
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return bytes.Contains(bytes.ToLower(b), []byte("microsoft"))
}

// Roots returns every readable Claude Code directory for the current user: Linux first,
// then (under WSL) the Windows profile's. Paths are de-duplicated after resolving links,
// so a ~/.claude symlinked into the Windows profile is listed once.
func Roots(e Env) []Root {
	var out []Root
	seen := map[string]bool{}
	names := map[string]int{}
	add := func(r Root) {
		if !isClaudeDir(r.Path) {
			return
		}
		key := Canonical(r.Path)
		if seen[key] {
			return
		}
		seen[key] = true
		if n := names[r.Name]; n > 0 {
			names[r.Name]++
			r.Name = r.Name + "-" + itoa(n+1)
		} else {
			names[r.Name] = 1
		}
		out = append(out, r)
	}

	user := sanitize(e.User)
	if v := e.Getenv("CLAUDE_CONFIG_DIR"); v != "" && filepath.IsAbs(v) {
		add(Root{Name: dirName(user, v), Path: v, Origin: "linux"})
	}
	for _, p := range homeDirs(e.Home) {
		add(Root{Name: dirName(user, p), Path: p, Origin: "linux"})
	}

	if !e.WSL {
		return out
	}
	for _, r := range windowsRoots(e) {
		add(r)
	}
	return out
}

// windowsRoots finds the Windows user's Claude directories. It asks Windows for the
// profile path; when interop is off (cmd.exe cannot run) it falls back to the profiles
// under <mount>/c/Users that this user can read.
func windowsRoots(e Env) []Root {
	var out []Root
	if e.WinEnv != nil && e.WinToLinux != nil {
		if env, err := e.WinEnv(); err == nil && env["USERPROFILE"] != "" {
			wuser := sanitize(env["USERNAME"])
			if wuser == "" {
				wuser = sanitize(lastWinElem(env["USERPROFILE"]))
			}
			name := wuser + "@windows"
			if v := env["CLAUDE_CONFIG_DIR"]; v != "" {
				if p := e.WinToLinux(v); p != "" {
					out = append(out, Root{Name: dirName(name, p), Path: p, Origin: "windows"})
				}
			}
			if home := e.WinToLinux(env["USERPROFILE"]); home != "" {
				for _, p := range homeDirs(home) {
					out = append(out, Root{Name: dirName(name, p), Path: p, Origin: "windows"})
				}
			}
			return out
		}
	}
	if e.Mount == "" {
		return nil
	}
	profiles, _ := os.ReadDir(filepath.Join(e.Mount, "c", "Users"))
	for _, d := range profiles {
		switch strings.ToLower(d.Name()) {
		case "public", "default", "default user", "all users", "defaultapppool", "wdagutilityaccount":
			continue
		}
		home := filepath.Join(e.Mount, "c", "Users", d.Name())
		name := sanitize(d.Name()) + "@windows"
		for _, p := range homeDirs(home) {
			out = append(out, Root{Name: dirName(name, p), Path: p, Origin: "windows"})
		}
	}
	return out
}

// homeDirs lists the candidate Claude directories under a home folder: .claude, then
// .claude-* (alternate CLAUDE_CONFIG_DIRs such as ~/.claude-work) and .config/claude.
func homeDirs(home string) []string {
	if home == "" {
		return nil
	}
	out := []string{filepath.Join(home, ".claude")}
	entries, _ := os.ReadDir(home)
	var alt []string
	for _, d := range entries {
		n := d.Name()
		if strings.HasPrefix(n, ".claude-") || strings.HasPrefix(n, ".claude_") {
			alt = append(alt, filepath.Join(home, n))
		}
	}
	sort.Strings(alt)
	out = append(out, alt...)
	return append(out, filepath.Join(home, ".config", "claude"))
}

// dirName names a source: base for <home>/.claude, base-work for .claude-work, etc.
func dirName(base, p string) string {
	n := filepath.Base(p)
	switch {
	case n == ".claude":
		return base
	case strings.HasPrefix(n, ".claude-"), strings.HasPrefix(n, ".claude_"):
		if s := sanitize(n[len(".claude-"):]); s != "" {
			return base + "-" + s
		}
	case n == "claude" && filepath.Base(filepath.Dir(p)) == ".config":
		return base + "-config"
	}
	if s := sanitize(strings.TrimPrefix(n, ".")); s != "" && s != "claude" {
		return base + "-" + s
	}
	return base
}

func isClaudeDir(p string) bool {
	if fi, err := os.Stat(filepath.Join(p, "projects")); err == nil && fi.IsDir() {
		// Readability check: a directory we cannot list is of no use.
		if _, err := os.ReadDir(filepath.Join(p, "projects")); err == nil {
			return true
		}
	}
	_, err := os.Stat(filepath.Join(p, "history.jsonl"))
	return err == nil
}

// Canonical returns a comparison key for a directory: links resolved, case folded (drvfs
// paths are case-insensitive, and Linux homes rarely differ only by case).
func Canonical(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return strings.ToLower(filepath.Clean(p))
}

// sanitize keeps a name safe for session refs ("<source>:<id>") and URLs.
func sanitize(s string) string {
	var b strings.Builder
	for _, c := range strings.TrimSpace(s) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '@':
			b.WriteRune(c)
		case c == ' ':
			b.WriteByte('_')
		case c > 0x7f:
			b.WriteRune(c)
		}
	}
	return b.String()
}

func lastWinElem(p string) string {
	p = strings.TrimRight(p, `\/`)
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[i+1:]
	}
	return p
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// automountRoot reads [automount] root from /etc/wsl.conf (default "/mnt/").
func automountRoot() string {
	root := "/mnt/"
	f, err := os.Open("/etc/wsl.conf")
	if err != nil {
		return root
	}
	defer f.Close()
	section := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok && section == "automount" && strings.EqualFold(strings.TrimSpace(k), "root") {
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			if v != "" {
				root = strings.TrimSuffix(v, "/") + "/"
			}
		}
	}
	return root
}

// winVars are read from Windows in one cmd.exe call, separated by '?' (not allowed in
// Windows paths). cmd.exe echoes an unset %VAR% verbatim.
var winVars = []string{"USERPROFILE", "USERNAME", "CLAUDE_CONFIG_DIR"}

// windowsEnv asks Windows (via WSL interop) for the logged-in user's profile variables.
func windowsEnv(mount string) (map[string]string, error) {
	cmdExe, err := exec.LookPath("cmd.exe")
	if err != nil {
		// appendWindowsPath=false keeps System32 off PATH; interop may still work.
		cmdExe = filepath.Join(mount, "c", "Windows", "System32", "cmd.exe")
		if _, err := os.Stat(cmdExe); err != nil {
			return nil, err
		}
	}
	var expr []string
	for _, v := range winVars {
		expr = append(expr, "%"+v+"%")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cmdExe, "/d", "/c", "echo "+strings.Join(expr, "?"))
	// cmd.exe warns ("UNC paths are not supported") when started in a Linux directory.
	if d := filepath.Join(mount, "c"); isDir(d) {
		cmd.Dir = d
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseWinEnv(string(out)), nil
}

func parseWinEnv(out string) map[string]string {
	line := strings.TrimSpace(strings.ReplaceAll(out, "\r", ""))
	if i := strings.LastIndexByte(line, '\n'); i >= 0 {
		line = line[i+1:]
	}
	parts := strings.Split(line, "?")
	env := map[string]string{}
	for i, v := range winVars {
		if i < len(parts) {
			s := strings.TrimSpace(parts[i])
			if s != "" && s != "%"+v+"%" {
				env[v] = s
			}
		}
	}
	return env
}

// winToLinux maps a Windows path to its WSL path: wslpath when available, else the drive
// letter under the automount root. UNC paths (\\server\share) are not mapped.
func winToLinux(p, mount string) string {
	if out, err := exec.Command("wslpath", "-u", p).Output(); err == nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return s
		}
	}
	return driveToMount(p, mount)
}

func driveToMount(p, mount string) string {
	if len(p) < 2 || p[1] != ':' {
		return ""
	}
	d := p[0] | 0x20
	if d < 'a' || d > 'z' {
		return ""
	}
	rest := strings.Trim(strings.ReplaceAll(p[2:], `\`, "/"), "/")
	return filepath.Join(mount, string(d), rest)
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}
