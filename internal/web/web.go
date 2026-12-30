// Package web serves the file picker that Meadowboard shows in a dialog,
// and the API it calls. The picker is plain HTML, CSS and JavaScript
// modules, so it needs no build step.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/meadowboard/app-owncloud/internal/connect"
	"github.com/meadowboard/app-owncloud/internal/owncloud"
)

// Path is where the picker is. The manifest names it.
const Path = "/ui/picker"

//go:embed static
var static embed.FS

//go:embed picker.html
var pickerHTML string

var picker = template.Must(template.New("picker").Parse(pickerHTML))

// People knows who a request is from and acts for them at ownCloud.
// *connect.Connector implements it.
type People interface {
	Person(r *http.Request) (uuid.UUID, bool, error)
	Client(actorID uuid.UUID) *owncloud.Client
	Account(ctx context.Context, actorID uuid.UUID) (string, error)
	Disconnect(ctx context.Context, actorID uuid.UUID) error
}

// Options configure a Server. All are required.
type Options struct {
	// Workspace is the URL of the Meadowboard workspace, the only site that
	// may show the picker.
	Workspace string
	People    People
	Logger    *slog.Logger
}

// Server serves the picker.
type Server struct {
	o      Options
	origin string // of the workspace
}

// New returns a Server.
func New(o Options) (*Server, error) {
	u, err := url.Parse(o.Workspace)
	if err != nil {
		return nil, err
	}
	return &Server{o: o, origin: origin(u)}, nil
}

// origin writes a URL's origin the way browsers do, because the picker
// compares it with theirs.
func origin(u *url.URL) string {
	host := strings.ToLower(u.Host)
	if port := map[string]string{"http": ":80", "https": ":443"}[u.Scheme]; port != "" {
		host = strings.TrimSuffix(host, port)
	}
	return u.Scheme + "://" + host
}

// Handle adds the picker and its API to mux.
func (s *Server) Handle(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Path, s.page)
	files, err := fs.Sub(static, "static")
	if err != nil {
		panic(err) // the directory is embedded above
	}
	assets := http.StripPrefix("/ui/static/", http.FileServerFS(files))
	mux.HandleFunc("GET /ui/static/{file}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		assets.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /ui/api/session", s.api(s.session))
	mux.HandleFunc("DELETE /ui/api/connection", s.api(s.disconnect))
	mux.HandleFunc("GET /ui/api/spaces", s.api(s.spaces))
	mux.HandleFunc("GET /ui/api/files", s.api(s.list))
	mux.HandleFunc("GET /ui/api/files/{id}", s.api(s.file))
	mux.HandleFunc("GET /ui/api/search", s.api(s.search))
}

func (s *Server) page(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors "+s.origin)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	_ = picker.Execute(w, map[string]string{"Workspace": s.origin})
}

type handler func(ctx context.Context, actorID uuid.UUID, r *http.Request) (any, error)

// api answers a request from a person's session. The picker shows its own
// messages, so an error is only a short code.
func (s *Server) api(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		actorID, ok, err := s.o.People.Person(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !ok {
			answer(w, http.StatusUnauthorized, problem{"not_connected"})
			return
		}
		out, err := h(r.Context(), actorID, r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		answer(w, http.StatusOK, out)
	}
}

type problem struct {
	Error string `json:"error"`
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, connect.ErrNotConnected), errors.Is(err, owncloud.ErrUnauthorized):
		answer(w, http.StatusUnauthorized, problem{"not_connected"})
	case errors.Is(err, owncloud.ErrNotFound):
		answer(w, http.StatusNotFound, problem{"not_found"})
	case r.Context().Err() != nil:
		// The picker went on to something else and doesn't wait for this.
	default:
		s.o.Logger.ErrorContext(r.Context(), "the picker couldn't be answered", "path", r.Pattern, "error", err)
		answer(w, http.StatusBadGateway, problem{"unavailable"})
	}
}

func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type session struct {
	ActorID uuid.UUID `json:"actor_id"`
	Account string    `json:"account"`
}

func (s *Server) session(ctx context.Context, actorID uuid.UUID, _ *http.Request) (any, error) {
	account, err := s.o.People.Account(ctx, actorID)
	return session{ActorID: actorID, Account: account}, err
}

func (s *Server) disconnect(ctx context.Context, actorID uuid.UUID, _ *http.Request) (any, error) {
	return struct{}{}, s.o.People.Disconnect(ctx, actorID)
}

func (s *Server) spaces(ctx context.Context, actorID uuid.UUID, _ *http.Request) (any, error) {
	spaces, err := s.o.People.Client(actorID).Spaces(ctx)
	return struct {
		Spaces []owncloud.Space `json:"spaces"`
	}{spaces}, err
}

type files struct {
	Files []owncloud.File `json:"files"`
	// More says that there are more than these.
	More bool `json:"more"`
}

func (s *Server) list(ctx context.Context, actorID uuid.UUID, r *http.Request) (any, error) {
	found, more, err := s.o.People.Client(actorID).List(ctx, r.URL.Query().Get("folder"))
	return files{found, more}, err
}

func (s *Server) search(ctx context.Context, actorID uuid.UUID, r *http.Request) (any, error) {
	found, err := s.o.People.Client(actorID).Search(ctx, r.URL.Query().Get("q"), owncloud.MaxResults)
	return files{found, len(found) == owncloud.MaxResults}, err
}

// pick is what the picker hands to Meadowboard (AppBridgeAttachmentPick).
type pick struct {
	URL      string `json:"url"`
	Name     string `json:"name"`
	MimeType string `json:"mime_type"`
}

// file returns the link to a file. It asks ownCloud for the file, because
// one that is shared with the person has another id for everyone else.
func (s *Server) file(ctx context.Context, actorID uuid.UUID, r *http.Request) (any, error) {
	c := s.o.People.Client(actorID)
	f, err := c.File(ctx, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if f.Folder {
		return nil, owncloud.ErrNotFound
	}
	return pick{URL: c.Link(f.ID), Name: f.Name, MimeType: f.MimeType}, nil
}
