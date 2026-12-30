package connect

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/meadowboard/app-owncloud/internal/store"
	"github.com/meadowboard/app-owncloud/locales"
)

var (
	ada   = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000a1")
	appID = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000f1")
)

// memory is a Store for tests of the flow; the real one has its own.
type memory struct {
	mu       sync.Mutex
	conns    map[uuid.UUID]store.Connection
	sessions map[string]uuid.UUID
}

func (m *memory) SaveConnection(_ context.Context, c store.Connection) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.conns[c.ActorID] = c
	return nil
}

func (m *memory) Connection(_ context.Context, id uuid.UUID) (*store.Connection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.conns[id]
	if !ok {
		return nil, store.ErrNotConnected
	}
	return &c, nil
}

func (m *memory) UpdateConnection(_ context.Context, id uuid.UUID, change func(*store.Connection) (bool, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.conns[id]
	if !ok {
		return store.ErrNotConnected
	}
	keep, err := change(&c)
	if err != nil {
		return err
	}
	if m.conns[id] = c; !keep {
		delete(m.conns, id)
	}
	return nil
}

func (m *memory) DeleteConnection(_ context.Context, id uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.conns, id)
	return nil
}

func (m *memory) AddSession(_ context.Context, h []byte, id uuid.UUID, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[string(h)] = id
	return nil
}

func (m *memory) SessionActor(_ context.Context, h []byte) (uuid.UUID, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.sessions[string(h)]
	return id, ok, nil
}

// world is a Meadowboard, an ownCloud with its provider, and the app.
type world struct {
	t       *testing.T
	store   *memory
	c       *Connector
	mux     *http.ServeMux
	mb, oc  *httptest.Server
	cookies map[string]string

	mu         sync.Mutex
	challenges map[string]string // code -> challenge
	revoked    []string
	refreshes  int
	refreshErr string
	noRefresh  bool
	ocToken    string // the access token ownCloud accepts
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, store: &memory{conns: map[uuid.UUID]store.Connection{}, sessions: map[string]uuid.UUID{}},
		cookies: map[string]string{}, challenges: map[string]string{}, ocToken: "oc-1"}
	mb := http.NewServeMux()
	mb.HandleFunc("POST /oauth/token", func(rw http.ResponseWriter, r *http.Request) {
		id, secret, _ := r.BasicAuth()
		if id != "mb-client" || secret != "mb-secret" || r.FormValue("resource") != w.mb.URL+"/v1" || !w.proves(r) {
			http.Error(rw, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		reply(rw, `{"access_token":"mb-token","token_type":"Bearer","expires_in":3600,"refresh_token":"mb-refresh"}`)
	})
	mb.HandleFunc("GET /v1/me", func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mb-token" {
			http.Error(rw, "", http.StatusUnauthorized)
			return
		}
		reply(rw, fmt.Sprintf(`{"actor":{"id":%q,"kind":"app","display_name":"ownCloud"},"on_behalf_of":{"id":%q,"kind":"human","display_name":"Ada"},"role":"member","scopes":["attachments:write"]}`, appID, ada))
	})
	mb.HandleFunc("POST /oauth/revoke", func(_ http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.revoked = append(w.revoked, r.FormValue("client_id")+":"+r.FormValue("token"))
	})
	w.mb = httptest.NewTLSServer(mb)
	t.Cleanup(w.mb.Close)

	oc := http.NewServeMux()
	oc.HandleFunc("GET /.well-known/openid-configuration", func(rw http.ResponseWriter, _ *http.Request) {
		reply(rw, strings.ReplaceAll(`{"issuer":"X","authorization_endpoint":"X/authorize","token_endpoint":"X/token"}`, "X", w.oc.URL))
	})
	oc.HandleFunc("POST /token", func(rw http.ResponseWriter, r *http.Request) {
		if id, secret, _ := r.BasicAuth(); id != "oc-client" || secret != "oc-secret" {
			http.Error(rw, `{"error":"invalid_client"}`, http.StatusUnauthorized)
			return
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		if r.FormValue("grant_type") == "refresh_token" {
			w.refreshes++
			if w.refreshErr != "" {
				rw.Header().Set("Content-Type", "application/json")
				rw.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprintf(rw, `{"error":%q}`, w.refreshErr)
				return
			}
			w.ocToken = "oc-refreshed"
			reply(rw, `{"access_token":"oc-refreshed","token_type":"Bearer","expires_in":300,"refresh_token":"ocr-2"}`)
			return
		}
		if !w.provesLocked(r) {
			http.Error(rw, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		refresh := `,"refresh_token":"ocr-1"`
		if w.noRefresh {
			refresh = ""
		}
		reply(rw, `{"access_token":"`+w.ocToken+`","token_type":"Bearer","expires_in":300`+refresh+`}`)
	})
	oc.HandleFunc("GET /graph/v1.0/me", func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+w.ocToken {
			http.Error(rw, "", http.StatusUnauthorized)
			return
		}
		reply(rw, `{"displayName":"Ada L."}`)
	})
	w.oc = httptest.NewTLSServer(oc)
	t.Cleanup(w.oc.Close)

	cat, err := locales.Load()
	if err != nil {
		t.Fatal(err)
	}
	w.c, err = New(Options{
		BaseURL: "https://app.example.com", MeadowboardURL: w.mb.URL, ClientID: "mb-client", ClientSecret: "mb-secret",
		OwnCloudURL: w.oc.URL, Issuer: w.oc.URL, OwnCloudClientID: "oc-client", OwnCloudClientSecret: "oc-secret",
		SecretKey: bytes.Repeat([]byte{1}, 32), Store: w.store, Catalog: cat,
		HTTP: w.mb.Client(), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	w.c.o.HTTP = &http.Client{Transport: w.mb.Client().Transport.(*http.Transport).Clone()}
	w.c.o.HTTP.Transport.(*http.Transport).TLSClientConfig.RootCAs.AddCert(w.oc.Certificate())
	w.mux = http.NewServeMux()
	w.c.Handle(w.mux)
	return w
}

func reply(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

func (w *world) proves(r *http.Request) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.provesLocked(r)
}

// provesLocked checks PKCE, and that a code works once.
func (w *world) provesLocked(r *http.Request) bool {
	sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
	want, ok := w.challenges[r.FormValue("code")]
	delete(w.challenges, r.FormValue("code"))
	return ok && want == base64.RawURLEncoding.EncodeToString(sum[:])
}

// get opens one of the app's pages in the browser, which keeps its cookies.
func (w *world) get(path string) *httptest.ResponseRecorder {
	w.t.Helper()
	r := httptest.NewRequest(http.MethodGet, "https://app.example.com"+path, nil)
	for k, v := range w.cookies {
		r.AddCookie(&http.Cookie{Name: k, Value: v}) //nolint:gosec // a request's cookie has no attributes
	}
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, r)
	for _, ck := range rec.Result().Cookies() {
		if !ck.Secure || !ck.HttpOnly || ck.Path != "/" || ck.SameSite != http.SameSiteLaxMode {
			w.t.Errorf("cookie %s isn't protected: %+v", ck.Name, ck)
		}
		if w.cookies[ck.Name] = ck.Value; ck.MaxAge < 0 {
			delete(w.cookies, ck.Name)
		}
	}
	return rec
}

// approve signs the person in where rec sends them, and returns the
// callback they come back to.
func (w *world) approve(rec *httptest.ResponseRecorder, at *httptest.Server, code string) string {
	w.t.Helper()
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || rec.Code != http.StatusSeeOther || !strings.HasPrefix(u.String(), at.URL+"/") {
		w.t.Fatalf("got %d to %q, want a redirect to %s\n%s", rec.Code, u, at.URL, rec.Body)
	}
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
		w.t.Fatalf("no PKCE or state: %s", u)
	}
	w.mu.Lock()
	w.challenges[code] = q.Get("code_challenge")
	w.mu.Unlock()
	back, _ := url.Parse(q.Get("redirect_uri"))
	return back.Path + "?" + url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
}

var tokenPattern = regexp.MustCompile(`data-token="([A-Z0-9]+)"`)

// person returns who the page's session for the picker belongs to.
func (w *world) person(rec *httptest.ResponseRecorder) uuid.UUID {
	w.t.Helper()
	m := tokenPattern.FindStringSubmatch(rec.Body.String())
	if rec.Code != http.StatusOK || m == nil {
		w.t.Fatalf("no session: %d %s", rec.Code, rec.Body)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer "+m[1])
	id, ok, err := w.c.Person(r)
	if err != nil || !ok {
		w.t.Fatalf("the session doesn't work: %v, %v", ok, err)
	}
	return id
}

func (w *world) connect() *httptest.ResponseRecorder {
	w.t.Helper()
	rec := w.get(w.approve(w.get("/connect?locale=en"), w.mb, "mb-code"))
	return w.get(w.approve(rec, w.oc, "oc-code"))
}

func TestConnect_SignsInToBothAndHandsThePickerASession(t *testing.T) {
	w := newWorld(t)
	start := w.get("/connect")
	u, _ := url.Parse(start.Header().Get("Location"))
	if q := u.Query(); q.Get("resource") != w.mb.URL+"/v1" || q.Get("scope") != "attachments:write" || q.Get("client_id") != "mb-client" {
		t.Errorf("Meadowboard is asked with %v", q)
	}
	rec := w.get(w.approve(start, w.mb, "a"))
	u, _ = url.Parse(rec.Header().Get("Location"))
	if q := u.Query(); !strings.Contains(q.Get("scope"), "offline_access") || q.Get("prompt") != "consent" {
		t.Errorf("ownCloud is asked with %v", q)
	}
	done := w.get(w.approve(rec, w.oc, "b"))
	if got := w.person(done); got != ada {
		t.Errorf("the session belongs to %s, want %s", got, ada)
	}
	if csp := done.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") || done.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("headers = %v", done.Header())
	}
	if c := w.store.conns[ada]; c.AccountName != "Ada L." || c.RefreshToken != "ocr-1" {
		t.Errorf("connection = %+v", c)
	}
	if len(w.revoked) != 1 || w.revoked[0] != "mb-client:mb-refresh" {
		t.Errorf("revoked = %v, want the Meadowboard grant", w.revoked)
	}
	if strings.Contains(done.Body.String(), "oc-1") || strings.Contains(done.Body.String(), "ocr-1") {
		t.Error("an ownCloud token reached the browser")
	}
}

func TestConnect_AgainTakesOneStep(t *testing.T) {
	w := newWorld(t)
	w.connect()
	if got := w.person(w.get("/connect?actor=" + ada.String())); got != ada {
		t.Errorf("person = %s", got)
	}
	// Somebody else signed in to Meadowboard in this browser since.
	if rec := w.get("/connect?actor=" + appID.String()); rec.Code != http.StatusSeeOther {
		t.Errorf("another person got %d %s", rec.Code, rec.Body)
	}
	// A new browser only has to sign in to Meadowboard.
	w.cookies = map[string]string{}
	if got := w.person(w.get(w.approve(w.get("/connect"), w.mb, "c"))); got != ada {
		t.Errorf("person = %s", got)
	}
}

func TestConnect_AskOwnCloudAgainWhenItNoLongerLetsUsIn(t *testing.T) {
	w := newWorld(t)
	w.connect()
	w.ocToken = "oc-2" // the stored token was revoked
	rec := w.get("/connect?actor=" + ada.String())
	rec = w.get(w.approve(rec, w.mb, "d"))
	if got := w.person(w.get(w.approve(rec, w.oc, "e"))); got != ada {
		t.Errorf("person = %s", got)
	}
	if w.store.conns[ada].AccessToken != "oc-2" {
		t.Errorf("connection = %+v", w.store.conns[ada])
	}
}

func TestConnect_OnlyTheBrowserThatStartedCanFinish(t *testing.T) {
	w := newWorld(t)
	back := w.approve(w.get("/connect"), w.mb, "f")
	mine := w.cookies

	// The victim of a forwarded callback has no cookie, or another one.
	w.cookies = map[string]string{}
	if rec := w.get(back); rec.Code != http.StatusBadRequest {
		t.Errorf("without a cookie: %d", rec.Code)
	}
	w.get("/connect")
	if rec := w.get(back); rec.Code != http.StatusBadRequest {
		t.Errorf("with another sign-in's cookie: %d", rec.Code)
	}

	// A Meadowboard code can't be used at the ownCloud step.
	w.cookies = mine
	if rec := w.get(strings.Replace(back, "/meadowboard", "/owncloud", 1)); rec.Code != http.StatusBadRequest {
		t.Errorf("at the wrong step: %d", rec.Code)
	}
	now := time.Now()
	w.c.now = func() time.Time { return now.Add(time.Hour) }
	if rec := w.get(back); rec.Code != http.StatusBadRequest {
		t.Errorf("after an hour: %d", rec.Code)
	}
	if len(w.store.conns) != 0 || len(w.store.sessions) != 0 {
		t.Error("something was connected")
	}
}

func TestConnect_Refused(t *testing.T) {
	w := newWorld(t)
	back, _ := url.Parse(w.approve(w.get("/connect"), w.mb, "g"))
	rec := w.get(back.Path + "?error=access_denied&state=" + url.QueryEscape(back.Query().Get("state")))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Not connected") || strings.Contains(rec.Body.String(), "data-token") {
		t.Errorf("denied: %d %s", rec.Code, rec.Body)
	}

	w.noRefresh = true
	if rec := w.connect(); rec.Code != http.StatusBadGateway || len(w.store.conns) != 0 {
		t.Errorf("without a refresh token: %d, %v", rec.Code, w.store.conns)
	}
}

func TestClient_RefreshesOnce(t *testing.T) {
	w := newWorld(t)
	w.connect()
	expired := w.store.conns[ada]
	expired.ExpiresAt = time.Now()
	w.store.conns[ada] = expired
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if name, err := w.c.Client(ada).Me(context.Background()); err != nil || name != "Ada L." {
				t.Errorf("Me = %q, %v", name, err)
			}
		})
	}
	wg.Wait()
	if c := w.store.conns[ada]; w.refreshes != 1 || c.AccessToken != "oc-refreshed" || c.RefreshToken != "ocr-2" {
		t.Errorf("refreshed %d times, connection = %+v", w.refreshes, c)
	}
}

func TestClient_WhenTheRefreshTokenIsGone(t *testing.T) {
	w := newWorld(t)
	if _, err := w.c.Client(ada).Me(context.Background()); !errors.Is(err, ErrNotConnected) {
		t.Errorf("before connecting: %v", err)
	}
	w.connect()
	expire := w.store.conns[ada]
	expire.ExpiresAt = time.Now()
	w.store.conns[ada] = expire

	w.refreshErr = "temporarily_unavailable"
	if _, err := w.c.Client(ada).Me(context.Background()); err == nil || errors.Is(err, ErrNotConnected) {
		t.Errorf("while the provider is down: %v", err)
	}
	if len(w.store.conns) != 1 {
		t.Error("a passing failure disconnected the person")
	}
	// The provider built into ownCloud answers invalid_request.
	for _, code := range []string{"invalid_grant", "invalid_request"} {
		w.store.conns[ada] = expire
		w.refreshErr = code
		if _, err := w.c.Client(ada).Me(context.Background()); !errors.Is(err, ErrNotConnected) {
			t.Errorf("after %s: %v", code, err)
		}
		if len(w.store.conns) != 0 {
			t.Errorf("after %s: a dead connection was kept", code)
		}
	}
}

func TestPerson_IgnoresCookies(t *testing.T) {
	w := newWorld(t)
	w.connect()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: w.cookies[sessionCookie]}) //nolint:gosec // as above
	if _, ok, _ := w.c.Person(r); ok {
		t.Error("a cookie alone signs a request in")
	}
}

func TestSignInCookie_IsSealed(t *testing.T) {
	w := newWorld(t)
	w.get("/connect")
	b, err := base64.RawURLEncoding.DecodeString(w.cookies[signInCookie])
	if err != nil || json.Valid(b) || bytes.Contains(b, []byte("verifier")) {
		t.Errorf("cookie = %q", b)
	}
}
