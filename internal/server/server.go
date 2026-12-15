// Package server exposes the session index over a JSON API and serves the web UI.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bdrennan/claude-session-browser/internal/classify"
	"github.com/bdrennan/claude-session-browser/internal/config"
	"github.com/bdrennan/claude-session-browser/internal/enrich"
	"github.com/bdrennan/claude-session-browser/internal/pricing"
	"github.com/bdrennan/claude-session-browser/internal/sessions"
	"github.com/bdrennan/claude-session-browser/internal/uploads"
)

const refreshEvery = 5 * time.Second

type Server struct {
	cfg     *config.Config
	index   *sessions.Index
	enrich  *enrich.Store
	runner  *classify.Runner
	static  fs.FS
	uploads *uploads.Manager // nil when uploads are disabled

	checkMu sync.Mutex
	check   *pricing.CheckResult

	exportMu sync.Mutex
	exports  map[string]*exportJob
}

// New builds the server. up may be nil (uploads disabled); exports then spool to the
// system temp directory.
func New(cfg *config.Config, ix *sessions.Index, es *enrich.Store, runner *classify.Runner, static fs.FS, up *uploads.Manager) *Server {
	return &Server{cfg: cfg, index: ix, enrich: es, runner: runner, static: static, uploads: up, exports: map[string]*exportJob{}}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/meta", s.meta)
	mux.HandleFunc("GET /api/sources", s.sources)
	mux.HandleFunc("GET /api/sessions", s.listSessions)
	mux.HandleFunc("GET /api/sessions/{id}", s.getSession)
	mux.HandleFunc("GET /api/sessions/{id}/tools/{toolId}", s.getToolCall)
	mux.HandleFunc("GET /api/sessions/{id}/search", s.searchTools)
	mux.HandleFunc("PUT /api/sessions/{id}/enrichment", s.putEnrichment)
	mux.HandleFunc("POST /api/sessions/{id}/suggestion/{action}", s.resolveSuggestion)
	mux.HandleFunc("GET /api/usage", s.usage)
	mux.HandleFunc("POST /api/tags", s.addTag)
	mux.HandleFunc("DELETE /api/tags/{tag}", s.deleteTag)
	mux.HandleFunc("GET /api/classify", s.classifyStatus)
	mux.HandleFunc("POST /api/classify", s.classify)
	mux.HandleFunc("GET /api/sessions/{id}/prompts", s.prompts)
	mux.HandleFunc("POST /api/sessions/{id}/redaction-preview", s.redactionPreview)
	mux.HandleFunc("POST /api/exports", s.createExport)
	mux.HandleFunc("GET /api/exports/{token}", s.download)
	mux.HandleFunc("GET /api/uploads", s.listUploads)
	mux.HandleFunc("POST /api/uploads", s.addUpload)
	mux.HandleFunc("DELETE /api/uploads/{id}", s.deleteUpload)
	mux.HandleFunc("GET /api/pricing", s.pricing)
	mux.HandleFunc("POST /api/pricing/check", s.pricingCheck)
	mux.Handle("/", s.spa())
	return logRequests(sameOrigin(mux))
}

// CheckPricingDaily compares the price table with the live pricing page once a day.
func (s *Server) CheckPricingDaily(ctx context.Context) {
	for {
		s.runCheck(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}

func (s *Server) runCheck(ctx context.Context) pricing.CheckResult {
	res := s.index.Prices().Check(ctx)
	if res.Error != "" {
		log.Printf("pricing check: %s", res.Error)
	} else if len(res.Changes) > 0 {
		log.Printf("pricing check: %d differences from %s; run `csb pricing check -write`", len(res.Changes), pricing.PageURL)
	}
	s.checkMu.Lock()
	s.check = &res
	s.checkMu.Unlock()
	return res
}

func (s *Server) fresh(w http.ResponseWriter) bool {
	if err := s.index.Refresh(refreshEvery); err != nil {
		httpError(w, err, http.StatusInternalServerError)
		return false
	}
	return true
}

func (s *Server) meta(w http.ResponseWriter, r *http.Request) {
	if !s.fresh(w) {
		return
	}
	sources := []string{}
	for _, src := range s.index.Sources() {
		sources = append(sources, src.Name)
	}
	s.checkMu.Lock()
	check := s.check
	s.checkMu.Unlock()
	writeJSON(w, map[string]any{
		"tags":         s.enrich.Tags(),
		"sources":      sources,
		"modelLabels":  s.index.Prices().Labels(),
		"classifier":   s.runner.Status(),
		"pricingCheck": check,
		"uploads":      s.uploadsMeta(),
	})
}

// sourceRow is one directory the browser reads, for the Sources dialog.
type sourceRow struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`             // configured, discovered, team, upload
	Origin   string `json:"origin,omitempty"` // linux or windows, for discovered sources
	Path     string `json:"path,omitempty"`   // omitted for uploads (a temp folder)
	Exists   bool   `json:"exists"`
	Sessions int    `json:"sessions"`
	Archived int    `json:"archived"`
}

func (s *Server) sources(w http.ResponseWriter, r *http.Request) {
	if !s.fresh(w) {
		return
	}
	live, archived := s.index.SourceCounts()
	rows := []sourceRow{}
	for _, src := range s.index.Sources() {
		row := sourceRow{Name: src.Name, Kind: s.cfg.SourceKind(src), Origin: src.Origin,
			Sessions: live[src.Name], Archived: archived[src.Name]}
		if fi, err := os.Stat(src.Path); err == nil && fi.IsDir() {
			row.Exists = true
		}
		if row.Kind != "upload" {
			row.Path = src.Path
		}
		rows = append(rows, row)
	}
	d := s.cfg.Discovery
	if d.Log == nil {
		d.Log = []string{}
	}
	writeJSON(w, map[string]any{"sources": rows, "discovery": d})
}

// sessionRow is a summary with its enrichment attached. Its JSON id is the session's ref
// (unique even when an upload repeats a session id); sessionId is the bare id.
type sessionRow struct {
	sessions.Summary
	SessionID  string             `json:"sessionId"`
	Suggestion *enrich.Suggestion `json:"suggestion,omitempty"`
}

func (s *Server) row(sum sessions.Summary) sessionRow {
	info := s.info(sum)
	sum.Tags, sum.Note = info.Tags, info.Note
	id := sum.ID
	sum.ID = sum.Ref
	return sessionRow{Summary: sum, SessionID: id, Suggestion: info.Suggestion}
}

// info returns a session's tags, note and suggestion: from the enrichment file, or for
// uploaded sessions from memory (uploads are temporary, so is what is said about them).
func (s *Server) info(sum sessions.Summary) enrich.SessionInfo {
	if sum.Uploaded && s.uploads != nil {
		in := s.uploads.Session(sum.Source, sum.ID)
		return enrich.SessionInfo{Tags: in.Tags, Note: in.Note}
	}
	return s.enrich.Session(sum.ID)
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	if !s.fresh(w) {
		return
	}
	from, to, err := parseRange(r)
	if err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	list := s.index.Summaries(from, to)
	out := make([]sessionRow, len(list))
	for i := range list {
		out[i] = s.row(list[i])
	}
	writeJSON(w, out)
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	if !s.fresh(w) {
		return
	}
	d, err := s.index.Detail(r.PathValue("id"))
	if errors.Is(err, os.ErrNotExist) {
		httpError(w, err, http.StatusNotFound)
		return
	}
	if err != nil {
		httpError(w, err, http.StatusInternalServerError)
		return
	}
	row := s.row(d.Summary)
	d.Summary = row.Summary
	writeJSON(w, struct {
		*sessions.Detail
		Summary    sessionRow         `json:"summary"`
		Suggestion *enrich.Suggestion `json:"suggestion,omitempty"`
	}{d, row, row.Suggestion})
}

func (s *Server) getToolCall(w http.ResponseWriter, r *http.Request) {
	if !s.fresh(w) {
		return
	}
	c, err := s.index.ToolCall(r.PathValue("id"), r.PathValue("toolId"))
	if errors.Is(err, os.ErrNotExist) {
		httpError(w, err, http.StatusNotFound)
		return
	}
	if err != nil {
		httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, c)
}

func (s *Server) searchTools(w http.ResponseWriter, r *http.Request) {
	if !s.fresh(w) {
		return
	}
	v := r.URL.Query()
	res, err := s.index.Search(r.Context(), r.PathValue("id"), sessions.SearchQuery{
		Q: v.Get("q"), Engine: v.Get("engine"), Case: v.Get("case"), Scope: v.Get("scope"),
		Literal: v.Get("literal") == "1" || v.Get("literal") == "true",
	})
	var bad *sessions.SearchError
	switch {
	case errors.Is(err, os.ErrNotExist):
		httpError(w, err, http.StatusNotFound)
	case errors.As(err, &bad):
		httpError(w, err, http.StatusBadRequest)
	case err != nil:
		httpError(w, err, http.StatusInternalServerError)
	default:
		writeJSON(w, res)
	}
}

func (s *Server) putEnrichment(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tags []string `json:"tags"`
		Note string   `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	if !s.fresh(w) {
		return
	}
	sum, ok := s.index.Summary(r.PathValue("id"))
	if !ok {
		httpError(w, os.ErrNotExist, http.StatusNotFound)
		return
	}
	if sum.Uploaded && s.uploads != nil {
		s.uploads.SetSession(sum.Source, sum.ID, body.Tags, body.Note)
		writeJSON(w, s.info(sum))
		return
	}
	if err := s.enrich.SetSession(sum.ID, body.Tags, body.Note); err != nil {
		httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, s.enrich.Session(sum.ID))
}

func (s *Server) resolveSuggestion(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	if action != "accept" && action != "dismiss" {
		httpError(w, errors.New("action must be accept or dismiss"), http.StatusBadRequest)
		return
	}
	sum, ok := s.index.Summary(r.PathValue("id"))
	if !ok || sum.Uploaded {
		httpError(w, errors.New("no suggestion for this session"), http.StatusBadRequest)
		return
	}
	if err := s.enrich.ResolveSuggestion(sum.ID, action == "accept"); err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, s.enrich.Session(sum.ID))
}

func (s *Server) addTag(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Tag string `json:"tag"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Tag) == "" {
		httpError(w, errors.New("tag required"), http.StatusBadRequest)
		return
	}
	if err := s.enrich.AddTag(body.Tag); err != nil {
		httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, s.enrich.Tags())
}

func (s *Server) deleteTag(w http.ResponseWriter, r *http.Request) {
	if err := s.enrich.DeleteTag(r.PathValue("tag")); err != nil {
		httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, s.enrich.Tags())
}

func (s *Server) classifyStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.runner.Status())
}

// classify queues sessions for tag suggestions: explicit ids, or every session in
// [from, to] that has no tags and no pending suggestion.
func (s *Server) classify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs  []string  `json:"ids"`
		From time.Time `json:"from"`
		To   time.Time `json:"to"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	if !s.fresh(w) {
		return
	}
	// Tag suggestions cost API calls and are stored durably: not for (temporary) uploads.
	var ids []string
	for _, ref := range body.IDs {
		if sum, ok := s.index.Summary(ref); ok && !sum.Uploaded {
			ids = append(ids, sum.ID)
		}
	}
	if len(body.IDs) > 0 && len(ids) == 0 {
		httpError(w, errors.New("tag suggestions are not available for uploaded sessions"), http.StatusBadRequest)
		return
	}
	if len(ids) == 0 {
		for _, sum := range s.index.Summaries(body.From, body.To) {
			info := s.enrich.Session(sum.ID)
			if len(info.Tags) == 0 && sum.UserPrompts > 0 && !sum.Archived && !sum.Uploaded && (info.Suggestion == nil || info.Suggestion.Status == "error") {
				ids = append(ids, sum.ID)
			}
		}
	}
	n := s.runner.Enqueue(ids...)
	st := s.runner.Status()
	if st.Disabled != "" {
		httpError(w, errors.New(st.Disabled), http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]any{"queued": n, "status": st})
}

func (s *Server) pricing(w http.ResponseWriter, r *http.Request) {
	if !s.fresh(w) {
		return
	}
	t := s.index.Prices()
	// Models seen in transcripts, with whether the table prices them.
	type seen struct {
		Model  string `json:"model"`
		Label  string `json:"label"`
		Priced bool   `json:"priced"`
	}
	models := map[string]bool{}
	for _, sum := range s.index.Summaries(time.Time{}, time.Time{}) {
		for _, m := range sum.Models {
			models[m] = true
		}
	}
	out := []seen{}
	for m := range models {
		row, ok := t.Lookup(m, time.Now())
		sm := seen{Model: m, Priced: ok}
		if ok {
			sm.Label = row.Label
		}
		out = append(out, sm)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	s.checkMu.Lock()
	check := s.check
	s.checkMu.Unlock()
	writeJSON(w, map[string]any{"table": t, "seen": out, "check": check, "pageUrl": pricing.PageURL})
}

func (s *Server) pricingCheck(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.runCheck(r.Context()))
}

func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	if !s.fresh(w) {
		return
	}
	from, to, err := parseRange(r)
	if err != nil {
		httpError(w, err, http.StatusBadRequest)
		return
	}
	if from.IsZero() {
		from = time.Now().AddDate(0, 0, -7)
	}
	if to.IsZero() {
		to = time.Now()
	}
	loc := time.Local
	if tz := r.URL.Query().Get("tz"); tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	bucket := r.URL.Query().Get("bucket")
	if bucket == "" {
		bucket = "day"
		if to.Sub(from) <= 48*time.Hour {
			bucket = "hour"
		}
	}
	writeJSON(w, s.index.Usage(sessions.UsageQuery{
		From: from, To: to, Bucket: bucket, Loc: loc,
		Group:   r.URL.Query().Get("group"),
		TagsOf:  func(sum sessions.Summary) []string { return s.info(sum).Tags },
		Uploads: r.URL.Query().Get("uploads") == "1",
	}))
}

// spa serves the embedded frontend, falling back to index.html for client routes.
func (s *Server) spa() http.Handler {
	files := http.FileServerFS(s.static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if _, err := fs.Stat(s.static, p); err == nil {
				files.ServeHTTP(w, r)
				return
			}
		}
		http.ServeFileFS(w, r, s.static, "index.html")
	})
}

func parseRange(r *http.Request) (from, to time.Time, err error) {
	q := r.URL.Query()
	if v := q.Get("from"); v != "" {
		if from, err = time.Parse(time.RFC3339, v); err != nil {
			return
		}
	}
	if v := q.Get("to"); v != "" {
		to, err = time.Parse(time.RFC3339, v)
	}
	return
}

// sameOrigin refuses state-changing API requests that a browser sent from another site.
// The server has no login, so without this any web page could POST to it (an upload is
// a "simple" request that needs no CORS preflight). Requests from non-browser clients
// (no Sec-Fetch-Site or Origin header) are allowed.
func sameOrigin(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions || !strings.HasPrefix(r.URL.Path, "/api/") {
			h.ServeHTTP(w, r)
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
			if site != "same-origin" && site != "none" {
				httpError(w, errors.New("cross-site request refused"), http.StatusForbidden)
				return
			}
		} else if o := r.Header.Get("Origin"); o != "" {
			u, err := url.Parse(o)
			if err != nil || u.Host != r.Host {
				httpError(w, errors.New("cross-origin request refused"), http.StatusForbidden)
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("encode: %v", err)
	}
}

func httpError(w http.ResponseWriter, err error, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		h.ServeHTTP(w, r)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
		}
	})
}
