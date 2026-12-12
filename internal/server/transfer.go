package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/bdrennan/claude-session-browser/internal/bundle"
	"github.com/bdrennan/claude-session-browser/internal/redact"
	"github.com/bdrennan/claude-session-browser/internal/sessions"
	"github.com/bdrennan/claude-session-browser/internal/uploads"
)

// An export is prepared with POST /api/exports (validated, so errors reach the page) and
// downloaded with GET /api/exports/{token}, which the browser streams straight to disk.
const exportTTL = 15 * time.Minute

type exportJob struct {
	format, name string
	items        []exportItem
	skipped      []bundle.Skipped
	created      time.Time
}

type exportItem struct {
	files *sessions.SessionFiles
	spec  redact.Spec
	info  struct {
		tags []string
		note string
	}
}

type exportRequest struct {
	Format    string      `json:"format"`
	Name      string      `json:"name"`
	Redaction redact.Spec `json:"redaction"` // applies to sessions without their own
	Sessions  []struct {
		ID        string       `json:"id"`
		Redaction *redact.Spec `json:"redaction,omitempty"`
		// PromptEdits apply on top of whichever redaction the session uses.
		PromptEdits []redact.PromptEdit `json:"promptEdits,omitempty"`
	} `json:"sessions"`
}

func (s *Server) tempDir() string {
	if s.uploads != nil {
		return s.uploads.TempDir()
	}
	return os.TempDir()
}

func (s *Server) createExport(w http.ResponseWriter, r *http.Request) {
	var req exportRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<20)).Decode(&req); err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	format, err := bundle.NormalizeFormat(req.Format)
	if err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	if len(req.Sessions) == 0 {
		httpError(w, errors.New("no sessions to export"), http.StatusBadRequest)
		return
	}
	if !s.fresh(w) {
		return
	}
	job := &exportJob{format: format, name: bundle.SafeName(req.Name, ""), created: time.Now()}
	seen := map[string]bool{}
	for i, rs := range req.Sessions {
		spec := req.Redaction
		if rs.Redaction != nil {
			spec = *rs.Redaction
		}
		spec.PromptEdits = append(append([]redact.PromptEdit{}, spec.PromptEdits...), rs.PromptEdits...)
		if _, err := redact.New(spec); err != nil {
			httpError(w, fmt.Errorf("session %d: %w", i+1, err), http.StatusBadRequest)
			return
		}
		f, err := s.index.Files(rs.ID)
		if errors.Is(err, os.ErrNotExist) {
			job.skipped = append(job.skipped, bundle.Skipped{ID: rs.ID, Reason: "not found"})
			continue
		}
		if err != nil {
			httpError(w, err, http.StatusInternalServerError)
			return
		}
		key := f.Summary.Source + "/" + f.Summary.ID
		if seen[key] {
			continue
		}
		seen[key] = true
		if f.Main == "" {
			job.skipped = append(job.skipped, bundle.Skipped{ID: f.Summary.ID, Title: f.Summary.Title, Reason: "archived: Claude Code deleted its transcript"})
			continue
		}
		it := exportItem{files: f, spec: spec}
		in := s.info(f.Summary)
		it.info.tags, it.info.note = in.Tags, in.Note
		job.items = append(job.items, it)
	}
	if len(job.items) == 0 {
		httpError(w, errors.New("none of these sessions has a transcript to export"), http.StatusBadRequest)
		return
	}
	if job.name == "" {
		job.name = "claude-sessions-" + time.Now().Format("2006-01-02")
		if len(job.items) == 1 {
			sum := job.items[0].files.Summary
			job.name = bundle.SafeName(sum.Project+"-"+sum.ID[:min(8, len(sum.ID))], job.name)
		}
	}
	token := randomToken()
	s.exportMu.Lock()
	for t, j := range s.exports {
		if time.Since(j.created) > exportTTL {
			delete(s.exports, t)
		}
	}
	s.exports[token] = job
	s.exportMu.Unlock()
	skipped := job.skipped
	if skipped == nil {
		skipped = []bundle.Skipped{}
	}
	writeJSON(w, map[string]any{
		"url":      "/api/exports/" + token,
		"filename": job.name + bundle.Formats[format].Ext,
		"sessions": len(job.items),
		"skipped":  skipped,
	})
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	s.exportMu.Lock()
	job := s.exports[r.PathValue("token")]
	s.exportMu.Unlock()
	if job == nil || time.Since(job.created) > exportTTL {
		httpError(w, errors.New("export link expired; export again"), http.StatusNotFound)
		return
	}
	items := make([]bundle.Item, 0, len(job.items))
	for _, it := range job.items {
		rd, err := redact.New(it.spec)
		if err != nil {
			httpError(w, err, http.StatusBadRequest)
			return
		}
		sum := it.files.Summary
		items = append(items, bundle.Item{
			ID: sum.ID, Source: sum.Source, Title: sum.Title, Project: sum.Project, Start: sum.Start, End: sum.End,
			Tags: it.info.tags, Note: it.info.note,
			SourceDir: it.files.SourceDir, Main: it.files.Main, Agents: it.files.Agents, Redactor: rd,
		})
	}
	file := job.name + bundle.Formats[job.format].Ext
	w.Header().Set("Content-Type", bundle.Formats[job.format].ContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, file))
	w.Header().Set("Cache-Control", "no-store")
	if err := bundle.Export(w, job.format, job.name, s.tempDir(), items, job.skipped); err != nil {
		// Headers are gone; the truncated archive fails to open, and the log says why.
		log.Printf("export %s: %v", file, err)
	}
}

func (s *Server) prompts(w http.ResponseWriter, r *http.Request) {
	if !s.fresh(w) {
		return
	}
	f, err := s.index.Files(r.PathValue("id"))
	if errors.Is(err, os.ErrNotExist) {
		httpError(w, err, http.StatusNotFound)
		return
	}
	if err != nil {
		httpError(w, err, http.StatusInternalServerError)
		return
	}
	out := []redact.Prompt{}
	if f.Main != "" {
		fh, err := os.Open(f.Main)
		if err != nil {
			httpError(w, err, http.StatusInternalServerError)
			return
		}
		defer fh.Close()
		ps, err := redact.ListPrompts(fh)
		if err != nil {
			httpError(w, err, http.StatusInternalServerError)
			return
		}
		out = append(out, ps...)
	}
	writeJSON(w, out)
}

// redactionPreview runs a redaction over a session without writing anything, and returns
// how often each rule matched and the prompts as they would be exported.
func (s *Server) redactionPreview(w http.ResponseWriter, r *http.Request) {
	var spec redact.Spec
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<20)).Decode(&spec); err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	rd, err := redact.New(spec)
	if err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	if !s.fresh(w) {
		return
	}
	f, err := s.index.Files(r.PathValue("id"))
	if errors.Is(err, os.ErrNotExist) || err == nil && f.Main == "" {
		httpError(w, os.ErrNotExist, http.StatusNotFound)
		return
	}
	if err != nil {
		httpError(w, err, http.StatusInternalServerError)
		return
	}
	open := func(p string) (*os.File, bool) {
		fh, err := os.Open(p)
		if err != nil {
			httpError(w, err, http.StatusInternalServerError)
			return nil, false
		}
		return fh, true
	}
	fh, ok := open(f.Main)
	if !ok {
		return
	}
	err = rd.PrepareEdits(fh)
	fh.Close()
	if err != nil {
		httpError(w, err, http.StatusInternalServerError)
		return
	}
	// The main transcript is redacted through a pipe into the prompt lister.
	fh, ok = open(f.Main)
	if !ok {
		return
	}
	pr, pw := io.Pipe()
	go func() {
		_, err := rd.Stream(fh, pw, false)
		fh.Close()
		pw.CloseWithError(err)
	}()
	prompts, err := redact.ListPrompts(pr)
	_, _ = io.Copy(io.Discard, pr)
	if err != nil {
		httpError(w, err, http.StatusInternalServerError)
		return
	}
	for _, a := range f.Agents {
		if fh, ok = open(a); !ok {
			return
		}
		_, err = rd.Stream(fh, io.Discard, true)
		fh.Close()
		if err != nil {
			httpError(w, err, http.StatusInternalServerError)
			return
		}
	}
	if prompts == nil {
		prompts = []redact.Prompt{}
	}
	writeJSON(w, map[string]any{"stats": rd.Stats(), "prompts": prompts})
}

func (s *Server) uploadsMeta() map[string]any {
	if s.uploads == nil {
		return map[string]any{"enabled": false}
	}
	l := s.uploads.Limits()
	return map[string]any{
		"enabled": true, "maxUpload": l.MaxUpload, "maxUnpacked": l.MaxUnpacked,
		"ttlSeconds": int64(l.TTL.Seconds()), "count": len(s.uploads.List()),
	}
}

type uploadView struct {
	uploads.Upload
	Sessions []sessionRow `json:"sessions"`
}

func (s *Server) uploadViews(list []uploads.Upload) []uploadView {
	bySource := map[string][]sessionRow{}
	for _, sum := range s.index.Summaries(time.Time{}, time.Time{}) {
		if sum.Uploaded {
			bySource[sum.Source] = append(bySource[sum.Source], s.row(sum))
		}
	}
	out := make([]uploadView, 0, len(list))
	for _, u := range list {
		v := uploadView{Upload: u, Sessions: []sessionRow{}}
		for _, src := range u.Sources {
			v.Sessions = append(v.Sessions, bySource[src]...)
		}
		out = append(out, v)
	}
	return out
}

func (s *Server) listUploads(w http.ResponseWriter, r *http.Request) {
	if s.uploads == nil {
		writeJSON(w, []uploadView{})
		return
	}
	if !s.fresh(w) {
		return
	}
	writeJSON(w, s.uploadViews(s.uploads.List()))
}

// addUpload takes the archive as the raw request body (streamed, not multipart) with its
// file name in the X-Filename header.
func (s *Server) addUpload(w http.ResponseWriter, r *http.Request) {
	if s.uploads == nil {
		httpError(w, errors.New("uploads are disabled (uploads.enabled in config.yml)"), http.StatusForbidden)
		return
	}
	limit := s.uploads.Limits().MaxUpload
	if r.ContentLength > limit {
		httpError(w, fmt.Errorf("upload is larger than the %d MB limit", limit>>20), http.StatusRequestEntityTooLarge)
		return
	}
	name := r.Header.Get("X-Filename")
	if name == "" {
		name = "upload"
	}
	u, err := s.uploads.Add(name, http.MaxBytesReader(w, r.Body, limit+1))
	if err != nil {
		var tooBig *http.MaxBytesError
		code := http.StatusBadRequest
		if errors.As(err, &tooBig) {
			code = http.StatusRequestEntityTooLarge
		}
		httpError(w, err, code)
		return
	}
	if err := s.index.Refresh(0); err != nil {
		httpError(w, err, http.StatusInternalServerError)
		return
	}
	v := s.uploadViews([]uploads.Upload{*u})[0]
	log.Printf("upload %s: %d files, %d sessions", u.Name, u.Files, len(v.Sessions))
	writeJSON(w, v)
}

func (s *Server) deleteUpload(w http.ResponseWriter, r *http.Request) {
	if s.uploads == nil {
		httpError(w, os.ErrNotExist, http.StatusNotFound)
		return
	}
	if err := s.uploads.Remove(r.PathValue("id")); err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, os.ErrNotExist) {
			code = http.StatusNotFound
		}
		httpError(w, err, code)
		return
	}
	_ = s.index.Refresh(0)
	w.WriteHeader(http.StatusNoContent)
}

func randomToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
