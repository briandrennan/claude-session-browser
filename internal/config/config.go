// Package config loads the YAML configuration for the session browser.
package config

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/bdrennan/claude-session-browser/internal/discover"
)

// Source is one ~/.claude directory to index.
type Source struct {
	Name string `yaml:"name"`
	Path string `yaml:"path"`
	// Ephemeral marks an uploaded source (never from the config file).
	Ephemeral bool `yaml:"-"`
	// Origin is "linux" or "windows" for a discovered source, "" for a configured one.
	Origin string `yaml:"-"`
}

// Uploads configures sessions uploaded through the UI. They are temporary: kept in Dir
// (default <system temp>/csb-uploads), removed after TTL and when the server stops.
type Uploads struct {
	Enabled     *bool         `yaml:"enabled"` // default true
	Dir         string        `yaml:"dir"`
	TTL         time.Duration `yaml:"ttl"`          // default 24h
	MaxUpload   int64         `yaml:"max_upload"`   // bytes, default 1 GiB
	MaxUnpacked int64         `yaml:"max_unpacked"` // bytes, default 5 GiB
	MaxFiles    int           `yaml:"max_files"`    // transcript files per upload, default 100000
}

// On reports whether uploads are enabled.
func (u Uploads) On() bool { return u.Enabled == nil || *u.Enabled }

type Classifier struct {
	Model string `yaml:"model"`
	// Auto classifies sessions that have no tags and no suggestion once they
	// have been idle for MinIdle.
	Auto    bool          `yaml:"auto"`
	MinIdle time.Duration `yaml:"min_idle"`
}

// Search configures the tool-call content search.
type Search struct {
	// Engine is "auto" (ripgrep when on PATH, else Go regexp), "rg" or "go".
	Engine string `yaml:"engine"`
}

type Config struct {
	Listen      string   `yaml:"listen"`
	DataDir     string   `yaml:"data_dir"`
	PricingFile string   `yaml:"pricing_file"`
	Sources     []Source `yaml:"sources"`
	// Discover adds every other Claude directory the user can read on this machine:
	// ~/.claude-*, $CLAUDE_CONFIG_DIR and, under WSL, the Windows profile's. Default true.
	Discover *bool `yaml:"discover"`
	// Discovered is filled by RunDiscovery.
	Discovered []Source `yaml:"-"`
	// Discovery records what the last discovery did, for the log and the UI.
	Discovery DiscoveryInfo `yaml:"-"`
	// TeamDirs hold one folder per person, each produced by `csb export`
	// (<team_dir>/<name>/projects/...). Every such folder becomes a source.
	TeamDirs    []string   `yaml:"team_dirs"`
	DefaultTags []string   `yaml:"default_tags"`
	Classifier  Classifier `yaml:"classifier"`
	Search      Search     `yaml:"search"`
	Uploads     Uploads    `yaml:"uploads"`
}

// Load reads path, or returns defaults when path does not exist.
func Load(path string) (*Config, error) {
	cfg := Default()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil {
		if err := yaml.Unmarshal(b, cfg); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	return cfg, cfg.normalize(filepath.Dir(path))
}

func (c *Config) normalize(baseDir string) error {
	abs := func(p string) (string, error) {
		p, err := ExpandHome(p)
		if err != nil || filepath.IsAbs(p) {
			return p, err
		}
		return filepath.Join(baseDir, p), nil
	}
	var err error
	for i := range c.Sources {
		if c.Sources[i].Path, err = abs(c.Sources[i].Path); err != nil {
			return err
		}
		if c.Sources[i].Name == "" {
			c.Sources[i].Name = filepath.Base(filepath.Dir(c.Sources[i].Path))
		}
	}
	for i := range c.TeamDirs {
		if c.TeamDirs[i], err = abs(c.TeamDirs[i]); err != nil {
			return err
		}
	}
	if c.DataDir, err = abs(c.DataDir); err != nil {
		return err
	}
	if c.PricingFile, err = abs(c.PricingFile); err != nil {
		return err
	}
	c.Search.Engine = strings.ToLower(strings.TrimSpace(c.Search.Engine))
	switch c.Search.Engine {
	case "":
		c.Search.Engine = "auto"
	case "auto", "rg", "go":
	default:
		return fmt.Errorf("search.engine must be auto, rg or go, not %q", c.Search.Engine)
	}
	u := &c.Uploads
	if u.Dir == "" {
		u.Dir = filepath.Join(os.TempDir(), "csb-uploads")
	} else if u.Dir, err = abs(u.Dir); err != nil {
		return err
	}
	if u.TTL <= 0 {
		u.TTL = 24 * time.Hour
	}
	if u.MaxUpload <= 0 {
		u.MaxUpload = 1 << 30
	}
	if u.MaxUnpacked <= 0 {
		u.MaxUnpacked = 5 << 30
	}
	if u.MaxFiles <= 0 {
		u.MaxFiles = 100_000
	}
	if c.Classifier.MinIdle == 0 {
		c.Classifier.MinIdle = 30 * time.Minute
	}
	return nil
}

// DiscoveryInfo describes the last discovery run.
type DiscoveryInfo struct {
	Ran bool     `json:"ran"` // false when discovery is off
	WSL bool     `json:"wsl"`
	Log []string `json:"log"` // what was found or skipped, and why
}

// Logf logs a discovery message and keeps it for the UI.
func (c *Config) Logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	c.Discovery.Log = append(c.Discovery.Log, strings.TrimPrefix(msg, "discover: "))
	log.Print(msg)
}

// SourceKind says where a source came from: "configured", "discovered", "team" or "upload".
func (c *Config) SourceKind(s Source) string {
	switch {
	case s.Ephemeral:
		return "upload"
	case s.Origin != "":
		return "discovered"
	}
	for _, x := range c.Sources {
		if x.Name == s.Name {
			return "configured"
		}
	}
	return "team"
}

// DiscoverOn reports whether discovery is enabled.
func (c *Config) DiscoverOn() bool { return c.Discover == nil || *c.Discover }

// AddSource adds a source given on the command line as "path" or "name=path". A relative
// path is taken from the working directory; the name defaults to the directory's parent's
// name (as for sources in the config file), made unique.
func (c *Config) AddSource(spec string) error {
	name, p, ok := strings.Cut(spec, "=")
	if !ok || strings.ContainsAny(name, `/\`) {
		name, p = "", spec
	}
	p, err := ExpandHome(p)
	if err != nil {
		return err
	}
	if p, err = filepath.Abs(p); err != nil {
		return err
	}
	if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
		return fmt.Errorf("claude directory %s: not a readable directory", p)
	}
	key := discover.Canonical(p)
	for _, s := range c.Sources {
		if discover.Canonical(s.Path) == key {
			return nil
		}
	}
	if name == "" {
		name = filepath.Base(filepath.Dir(p))
	}
	c.Sources = append(c.Sources, Source{Name: c.uniqueName(name), Path: p})
	return nil
}

// RunDiscovery finds the Claude directories on this machine (see package discover) and
// keeps those that no configured source already points at.
func (c *Config) RunDiscovery(roots []discover.Root) {
	c.Discovered = nil
	have := map[string]string{}
	for _, s := range c.Sources {
		have[discover.Canonical(s.Path)] = s.Name
	}
	for _, r := range roots {
		if name, ok := have[discover.Canonical(r.Path)]; ok {
			c.Logf("discover: %s is already the configured source %q", r.Path, name)
			continue
		}
		c.Discovered = append(c.Discovered, Source{Name: c.uniqueName(r.Name), Path: r.Path, Origin: r.Origin})
	}
}

func (c *Config) uniqueName(name string) string {
	taken := map[string]bool{}
	for _, s := range c.Sources {
		taken[s.Name] = true
	}
	for _, s := range c.Discovered {
		taken[s.Name] = true
	}
	n := name
	for i := 2; taken[n]; i++ {
		n = fmt.Sprintf("%s-%d", name, i)
	}
	return n
}

// LocalSources returns the configured and discovered sources (not team folders).
func (c *Config) LocalSources() []Source {
	return append(append([]Source{}, c.Sources...), c.Discovered...)
}

// AllSources returns the configured and discovered sources plus one per person folder
// found in TeamDirs. It is re-evaluated on every index refresh so new exports appear.
func (c *Config) AllSources() []Source {
	local := c.LocalSources()
	seen := map[string]bool{}
	for _, s := range local {
		seen[s.Name] = true
	}
	var team []Source
	for _, dir := range c.TeamDirs {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			if !e.IsDir() || seen[e.Name()] {
				continue
			}
			if fi, err := os.Stat(filepath.Join(p, "projects")); err == nil && fi.IsDir() {
				seen[e.Name()] = true
				team = append(team, Source{Name: e.Name(), Path: p})
			}
		}
	}
	sort.Slice(team, func(i, j int) bool { return team[i].Name < team[j].Name })
	return append(local, team...)
}

func ExpandHome(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, strings.TrimPrefix(p, "~")), nil
	}
	return p, nil
}

func Default() *Config {
	user := discover.UserName()
	if user == "" {
		user = "me"
	}
	return &Config{
		Listen:      "127.0.0.1:8484",
		DataDir:     "./data",
		PricingFile: "./pricing.yml",
		Sources:     []Source{{Name: user, Path: "~/.claude"}},
		DefaultTags: []string{"exploration", "feature-dev", "bug-fixing", "performance-engineering", "simplification", "code-review", "testing"},
		Classifier:  Classifier{Model: "claude-haiku-5-5", Auto: true},
		Search:      Search{Engine: "auto"},
	}
}
