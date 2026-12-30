package connect

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"
)

const (
	// The __Host- prefix makes browsers insist on https and this host.
	signInCookie  = "__Host-owncloud-sign-in"
	sessionCookie = "__Host-owncloud-session"
	// signInTime is how long a sign-in may take.
	signInTime = 15 * time.Minute
)

//go:embed page.html
var pageHTML string

//go:embed page.css connected.js
var files embed.FS

var page = template.Must(template.New("page").Parse(pageHTML))

// Handle adds the sign-in's pages to mux.
func (c *Connector) Handle(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Path, c.start)
	mux.HandleFunc("GET "+MeadowboardCallbackPath, c.fromMeadowboard)
	mux.HandleFunc("GET "+OwnCloudCallbackPath, c.fromOwnCloud)
	static := http.StripPrefix(Path+"/", http.FileServerFS(files))
	for _, name := range []string{"page.css", "connected.js"} {
		mux.HandleFunc("GET "+Path+"/"+name, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			static.ServeHTTP(w, r)
		})
	}
}

// step says which sign-in the browser was sent to.
type step string

const (
	atMeadowboard step = "meadowboard"
	atOwnCloud    step = "owncloud"
)

// signIn is a sign-in on its way. The browser carries it in a cookie that
// only the app can read or make, which ties the sign-in to the browser.
type signIn struct {
	Step     step      `json:"step"`
	State    string    `json:"state"`
	Verifier string    `json:"verifier"`
	Locale   string    `json:"locale"`
	Expires  time.Time `json:"expires"`
	// ActorID is who signed in to Meadowboard, once that is known.
	ActorID uuid.UUID `json:"actor_id"`
}

// start begins the sign-in. A browser that has a working session gets
// another one straight away, so the picker can ask again at any time.
func (c *Connector) start(w http.ResponseWriter, r *http.Request) {
	locale := c.o.Catalog.Locale(r.URL.Query().Get("locale"))
	if ck, err := r.Cookie(sessionCookie); err == nil {
		actorID, ok, err := c.o.Store.SessionActor(r.Context(), hash(ck.Value))
		// The picker says who is signed in to Meadowboard. If that is
		// someone else by now, this browser's session is of no use.
		if err == nil && ok && r.URL.Query().Get("actor") == actorID.String() && c.works(r.Context(), actorID) {
			c.finish(w, r, actorID, locale)
			return
		}
	}
	s := c.begin(atMeadowboard, uuid.Nil, locale)
	c.send(w, r, s, c.meadowboard, oauth2.SetAuthURLParam("resource", c.resource()))
}

func (c *Connector) begin(at step, actorID uuid.UUID, locale string) signIn {
	return signIn{Step: at, State: rand.Text(), Verifier: oauth2.GenerateVerifier(), Locale: locale,
		Expires: c.now().Add(signInTime), ActorID: actorID}
}

// send takes the browser to a sign-in and remembers it in the cookie.
func (c *Connector) send(w http.ResponseWriter, r *http.Request, s signIn, cfg *oauth2.Config, opts ...oauth2.AuthCodeOption) {
	b, err := json.Marshal(s)
	if err != nil {
		c.fail(w, r, s.Locale, err)
		return
	}
	sealed := c.state.Seal(nil, nil, b, nil) //nolint:gosec // the cipher makes a random nonce itself
	http.SetCookie(w, cookie(signInCookie, base64.RawURLEncoding.EncodeToString(sealed), signInTime))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, cfg.AuthCodeURL(s.State, append(opts, oauth2.S256ChallengeOption(s.Verifier))...), http.StatusSeeOther)
}

// resume returns the sign-in that the browser comes back from, with the
// code, or false when it isn't one this browser started.
func (c *Connector) resume(r *http.Request, at step) (s signIn, code string, ok bool) {
	ck, err := r.Cookie(signInCookie)
	if err != nil {
		return signIn{}, "", false
	}
	sealed, err := base64.RawURLEncoding.DecodeString(ck.Value)
	if err != nil {
		return signIn{}, "", false
	}
	b, err := c.state.Open(nil, nil, sealed, nil)
	if err != nil || json.Unmarshal(b, &s) != nil {
		return signIn{}, "", false
	}
	q := r.URL.Query()
	ok = s.Step == at && s.Expires.After(c.now()) && s.State != "" &&
		subtle.ConstantTimeCompare([]byte(s.State), []byte(q.Get("state"))) == 1
	return s, q.Get("code"), ok
}

func (c *Connector) fromMeadowboard(w http.ResponseWriter, r *http.Request) {
	s, code, ok := c.resume(r, atMeadowboard)
	if !ok {
		c.show(w, http.StatusBadRequest, s.Locale, "expired", "")
		return
	}
	if code == "" {
		c.refused(w, r, s)
		return
	}
	actorID, err := c.identify(r.Context(), code, s.Verifier)
	if err != nil {
		c.fail(w, r, s.Locale, err)
		return
	}
	if c.works(r.Context(), actorID) {
		c.finish(w, r, actorID, s.Locale)
		return
	}
	cfg, err := c.ownCloud(r.Context())
	if err != nil {
		c.fail(w, r, s.Locale, err)
		return
	}
	// Providers only hand out a token that lasts when the person agrees.
	c.send(w, r, c.begin(atOwnCloud, actorID, s.Locale), cfg, oauth2.SetAuthURLParam("prompt", "consent"))
}

func (c *Connector) fromOwnCloud(w http.ResponseWriter, r *http.Request) {
	s, code, ok := c.resume(r, atOwnCloud)
	if !ok || s.ActorID == uuid.Nil {
		c.show(w, http.StatusBadRequest, s.Locale, "expired", "")
		return
	}
	if code == "" {
		c.refused(w, r, s)
		return
	}
	if err := c.connectAccount(r.Context(), s.ActorID, code, s.Verifier); err != nil {
		c.fail(w, r, s.Locale, err)
		return
	}
	c.finish(w, r, s.ActorID, s.Locale)
}

// finish gives the browser its sessions: a cookie for this window's next
// visit, and a token for the picker that opened the window.
func (c *Connector) finish(w http.ResponseWriter, r *http.Request, actorID uuid.UUID, locale string) {
	own, err := c.newSession(r.Context(), actorID)
	if err != nil {
		c.fail(w, r, locale, err)
		return
	}
	forPicker, err := c.newSession(r.Context(), actorID)
	if err != nil {
		c.fail(w, r, locale, err)
		return
	}
	http.SetCookie(w, cookie(sessionCookie, own, sessionLength))
	http.SetCookie(w, cookie(signInCookie, "", -time.Second))
	c.show(w, http.StatusOK, locale, "connected", forPicker)
}

// refused answers a sign-in that came back without a code.
func (c *Connector) refused(w http.ResponseWriter, r *http.Request, s signIn) {
	reason := r.URL.Query().Get("error")
	if reason == "access_denied" {
		c.show(w, http.StatusOK, s.Locale, "denied", "")
		return
	}
	c.o.Logger.WarnContext(r.Context(), "a sign-in was refused", "at", s.Step, "error", reason, "description", r.URL.Query().Get("error_description"))
	c.show(w, http.StatusBadGateway, s.Locale, "failed", "")
}

func (c *Connector) fail(w http.ResponseWriter, r *http.Request, locale string, err error) {
	c.o.Logger.ErrorContext(r.Context(), "a sign-in failed", "error", err)
	c.show(w, http.StatusBadGateway, locale, "failed", "")
}

// show writes a page. outcome is part of its message keys: connected,
// denied, expired or failed.
func (c *Connector) show(w http.ResponseWriter, status int, locale, outcome, token string) {
	locale = c.o.Catalog.Locale(locale)
	msg := func(key string) string { return c.o.Catalog.Format(locale, key, nil) }
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	again := ""
	if token == "" {
		again = c.o.BaseURL + Path + "?" + url.Values{"locale": {locale}}.Encode()
	}
	_ = page.Execute(w, map[string]string{
		"Locale":     locale,
		"Base":       c.o.BaseURL + Path,
		"Title":      msg("connect." + outcome + ".title"),
		"Text":       msg("connect." + outcome + ".text"),
		"Again":      again,
		"AgainLabel": msg("connect.again"),
		"Token":      token,
	})
}

func cookie(name, value string, age time.Duration) *http.Cookie {
	// Lax, because the browser comes back from another site.
	return &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: int(age.Seconds()), Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
}
