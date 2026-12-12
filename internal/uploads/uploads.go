// Package uploads keeps sessions people upload for analysis. Uploads are temporary: they
// live in a per-run folder under the system temp directory, expire after a TTL, are removed
// when the server stops, and folders left behind by a crashed run are swept on the next
// start. Tags and notes on uploaded sessions are kept in memory only.
package uploads

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bdrennan/claude-session-browser/internal/bundle"
	"github.com/bdrennan/claude-session-browser/internal/config"
)

// SourcePrefix starts the source name of every uploaded session.
const SourcePrefix = "upload:"

const (
	heartbeatFile  = "alive"
	heartbeatEvery = time.Minute
	staleAfter     = 10 * time.Minute // a run folder whose heartbeat is older belongs to a dead process
)

// Upload is one uploaded archive.
type Upload struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	File     string    `json:"file"`
	Format   string    `json:"format"`
	Created  time.Time `json:"created"`
	Expires  time.Time `json:"expires"`
	Files    int       `json:"files"`
	Bytes    int64     `json:"bytes"`
	Skipped  int       `json:"skipped"`
	Sources  []string  `json:"sources"`
	dir      string
	roots    map[string]string                 // source -> folder
	manifest map[string]bundle.ManifestSession // by source + "/" + session id
}

// Info is the in-memory enrichment of an uploaded session.
type Info struct {
	Tags []string `json:"tags"`
	Note string   `json:"note"`
}

type Manager struct {
	cfg config.Uploads
	run string // this process's folder

	mu      sync.Mutex
	uploads map[string]*Upload
	enrich  map[string]Info // by source + "/" + session id
	closed  bool
}

// New sweeps stale run folders and creates this run's folder.
func New(cfg config.Uploads) (*Manager, error) {
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return nil, err
	}
	sweep(cfg.Dir)
	run, err := os.MkdirTemp(cfg.Dir, fmt.Sprintf("run-%d-", os.Getpid()))
	if err != nil {
		return nil, err
	}
	m := &Manager{cfg: cfg, run: run, uploads: map[string]*Upload{}, enrich: map[string]Info{}}
	m.touch()
	return m, nil
}

// sweep removes run folders whose heartbeat stopped (their server crashed or was killed).
func sweep(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "run-") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		t := time.Time{}
		if fi, err := os.Stat(filepath.Join(p, heartbeatFile)); err == nil {
			t = fi.ModTime()
		} else if fi, err := e.Info(); err == nil {
			t = fi.ModTime()
		}
		if time.Since(t) > staleAfter {
			if err := os.RemoveAll(p); err == nil {
				log.Printf("uploads: removed stale folder %s", p)
			}
		}
	}
}

func (m *Manager) touch() {
	now := time.Now()
	hb := filepath.Join(m.run, heartbeatFile)
	if err := os.Chtimes(hb, now, now); err != nil {
		_ = os.WriteFile(hb, nil, 0o600)
	}
}

// TempDir is a folder for short-lived files (export spooling), removed with the run.
func (m *Manager) TempDir() string {
	d := filepath.Join(m.run, "tmp")
	_ = os.MkdirAll(d, 0o700)
	return d
}

// Limits returns the configured upload limits.
func (m *Manager) Limits() config.Uploads { return m.cfg }

// Run keeps the heartbeat fresh and expires uploads until done is closed, then removes
// this run's folder. onChange is called after uploads expire.
func (m *Manager) Run(done <-chan struct{}, onChange func()) {
	t := time.NewTicker(heartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-done:
			m.Close()
			return
		case <-t.C:
			m.touch()
			if m.expire() > 0 && onChange != nil {
				onChange()
			}
		}
	}
}

// Close removes every upload and this run's folder.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.closed = true
	m.uploads = map[string]*Upload{}
	if err := os.RemoveAll(m.run); err != nil {
		log.Printf("uploads: remove %s: %v", m.run, err)
	}
}

func (m *Manager) expire() int {
	m.mu.Lock()
	var gone []*Upload
	for id, u := range m.uploads {
		if time.Now().After(u.Expires) {
			gone = append(gone, u)
			delete(m.uploads, id)
			m.dropEnrichment(u)
		}
	}
	m.mu.Unlock()
	for _, u := range gone {
		_ = os.RemoveAll(u.dir)
		log.Printf("uploads: %s expired", u.Name)
	}
	return len(gone)
}

var archiveExt = regexp.MustCompile(`(?i)(\.tar\.gz|\.tgz|\.tar|\.zip|\.jsonl|\.gz)$`)

// Add stores and unpacks an upload read from r (at most MaxUpload bytes).
func (m *Manager) Add(fileName string, r io.Reader) (*Upload, error) {
	id := randomID()
	dir := filepath.Join(m.run, "u-"+id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(dir)
		}
	}()
	// Spool the upload: zip needs random access, and a broken upload must leave nothing behind.
	f, err := os.CreateTemp(dir, "upload-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(r, m.cfg.MaxUpload+1))
	if err != nil {
		return nil, fmt.Errorf("receive upload: %w", err)
	}
	if n > m.cfg.MaxUpload {
		return nil, fmt.Errorf("upload is larger than %s", human(m.cfg.MaxUpload))
	}
	if n == 0 {
		return nil, errors.New("upload is empty")
	}
	data := filepath.Join(dir, "data")
	res, err := bundle.Extract(f, fileName, data, bundle.Limits{MaxBytes: m.cfg.MaxUnpacked, MaxFiles: m.cfg.MaxFiles})
	if errors.Is(err, bundle.ErrLimit) {
		return nil, fmt.Errorf("upload unpacks to more than %s", human(m.cfg.MaxUnpacked))
	}
	if err != nil {
		return nil, err
	}
	f.Close()
	_ = os.Remove(f.Name())
	roots, err := bundle.Layout(data)
	if err != nil {
		return nil, err
	}
	if len(roots) == 0 {
		return nil, errors.New("no Claude Code transcripts found in the upload")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("server is shutting down")
	}
	base := bundle.SafeName(strings.ToLower(archiveExt.ReplaceAllString(filepath.Base(strings.ReplaceAll(fileName, `\`, "/")), "")), "upload")
	name := base
	for i := 2; m.nameTaken(name); i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	now := time.Now()
	u := &Upload{
		ID: id, Name: name, File: filepath.Base(fileName), Format: res.Format, Created: now, Expires: now.Add(m.cfg.TTL),
		Files: res.Files, Bytes: res.Bytes, Skipped: res.Skipped, dir: dir, roots: map[string]string{}, manifest: map[string]bundle.ManifestSession{},
	}
	byPath := map[string]string{} // root path -> source name
	for _, rt := range roots {
		src := SourcePrefix + name
		if len(roots) > 1 && rt.Name != "" {
			src += "-" + bundle.SafeName(rt.Name, "root")
		}
		for j := 2; contains(u.Sources, src); j++ {
			src = fmt.Sprintf("%s%s-%d", SourcePrefix, name, j)
		}
		u.Sources = append(u.Sources, src)
		byPath[filepath.Clean(rt.Path)] = src
		u.roots[src] = rt.Path
	}
	m.readManifests(u, data, byPath)
	m.uploads[id] = u
	ok = true
	return u, nil
}

// readManifests restores tags and notes from csb exports inside the upload.
func (m *Manager) readManifests(u *Upload, data string, byPath map[string]string) {
	_ = filepath.WalkDir(data, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != bundle.ManifestName {
			return err
		}
		mf, err := bundle.ReadManifest(p)
		if err != nil {
			log.Printf("uploads: %v", err)
			return nil
		}
		for _, s := range mf.Sessions {
			rel, err := filepath.Localize(s.Dir)
			if err != nil {
				continue
			}
			src, ok := byPath[filepath.Join(filepath.Dir(p), rel)]
			if !ok {
				continue
			}
			key := src + "/" + s.ID
			u.manifest[key] = s
			if len(s.Tags) > 0 || s.Note != "" {
				m.enrich[key] = Info{Tags: append([]string{}, s.Tags...), Note: s.Note}
			}
		}
		return nil
	})
}

func (m *Manager) nameTaken(name string) bool {
	for _, u := range m.uploads {
		if u.Name == name {
			return true
		}
	}
	return false
}

// Remove deletes an upload.
func (m *Manager) Remove(id string) error {
	m.mu.Lock()
	u, ok := m.uploads[id]
	if ok {
		delete(m.uploads, id)
		m.dropEnrichment(u)
	}
	m.mu.Unlock()
	if !ok {
		return os.ErrNotExist
	}
	return os.RemoveAll(u.dir)
}

func (m *Manager) dropEnrichment(u *Upload) {
	for k := range m.enrich {
		for _, s := range u.Sources {
			if strings.HasPrefix(k, s+"/") {
				delete(m.enrich, k)
			}
		}
	}
}

// List returns the current uploads, newest first.
func (m *Manager) List() []Upload {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Upload, 0, len(m.uploads))
	for _, u := range m.uploads {
		c := *u
		c.Sources = append([]string{}, u.Sources...)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// Sources returns one index source per root of every upload.
func (m *Manager) Sources() []config.Source {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []config.Source
	for _, u := range m.uploads {
		for _, src := range u.Sources {
			out = append(out, config.Source{Name: src, Path: u.roots[src], Ephemeral: true})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// IsUpload reports whether a source name belongs to an upload.
func IsUpload(source string) bool { return strings.HasPrefix(source, SourcePrefix) }

// Session returns the in-memory tags and note of an uploaded session.
func (m *Manager) Session(source, id string) Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	in := m.enrich[source+"/"+id]
	return Info{Tags: append([]string{}, in.Tags...), Note: in.Note}
}

// SetSession sets the in-memory tags and note of an uploaded session.
func (m *Manager) SetSession(source, id string, tags []string, note string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enrich[source+"/"+id] = Info{Tags: append([]string{}, tags...), Note: note}
}

func randomID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func human(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d bytes", n)
}
