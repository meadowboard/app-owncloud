// Package connect finds out who a person is in Meadowboard and which
// ownCloud account is theirs, and keeps them connected.
//
// Both sign-ins happen in one browser window, one after the other, so the
// account always belongs to the person at that browser: a link to the
// sign-in that someone else sent connects nobody else's account.
package connect

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/oauth"

	"github.com/meadowboard/app-owncloud/internal/owncloud"
	"github.com/meadowboard/app-owncloud/internal/store"
	"github.com/meadowboard/app-owncloud/locales"
)

// Paths of the sign-in. The callbacks are registered as redirect URIs: the
// first in the app's manifest, the second at ownCloud's provider.
const (
	Path                    = "/connect"
	MeadowboardCallbackPath = "/connect/meadowboard"
	OwnCloudCallbackPath    = "/connect/owncloud"
)

// scope is what the app asks a person for when they sign in to
// Meadowboard. The app only wants to know who they are, but a sign-in needs
// at least one scope, and this is the only one the app has.
const scope = "attachments:write"

// ErrNotConnected means that the person has to connect their ownCloud
// account, for the first time or again.
var ErrNotConnected = errors.New("connect: the person has no ownCloud account connected")

// Store keeps connections and sessions. *store.Store implements it.
type Store interface {
	SaveConnection(ctx context.Context, c store.Connection) error
	Connection(ctx context.Context, actorID uuid.UUID) (*store.Connection, error)
	UpdateConnection(ctx context.Context, actorID uuid.UUID, change func(*store.Connection) (bool, error)) error
	DeleteConnection(ctx context.Context, actorID uuid.UUID) error
	AddSession(ctx context.Context, tokenHash []byte, actorID uuid.UUID, expires time.Time) error
	SessionActor(ctx context.Context, tokenHash []byte) (uuid.UUID, bool, error)
}

// Options configure a Connector. All are required except UserAgent.
type Options struct {
	// BaseURL is the app's own URL.
	BaseURL string

	MeadowboardURL string
	ClientID       string
	ClientSecret   string

	OwnCloudURL          string
	Issuer               string
	OwnCloudClientID     string
	OwnCloudClientSecret string // empty for a public client

	// SecretKey protects a sign-in's state while it is in the browser.
	SecretKey []byte
	Store     Store
	Catalog   *locales.Catalog
	HTTP      *http.Client
	Logger    *slog.Logger
	UserAgent string
}

// Connector signs people in and acts for them at ownCloud.
type Connector struct {
	o           Options
	meadowboard *oauth2.Config
	state       cipher.AEAD
	now         func() time.Time

	mu       sync.Mutex
	endpoint *oauth2.Endpoint // of ownCloud's provider, once discovered
}

// New returns a Connector.
func New(o Options) (*Connector, error) {
	o.BaseURL = strings.TrimSuffix(o.BaseURL, "/")
	mb, err := oauth.AuthCode(o.MeadowboardURL+"/v1", o.ClientID, o.ClientSecret, o.BaseURL+MeadowboardCallbackPath, scope)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, o.SecretKey, nil, "sign-in state", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Connector{o: o, meadowboard: mb, state: aead, now: time.Now}, nil
}

// ownCloud returns the OAuth client of ownCloud's provider. Discovery is
// repeated until it works, so the app can start before ownCloud does.
func (c *Connector) ownCloud(ctx context.Context) (*oauth2.Config, error) {
	c.mu.Lock()
	ep := c.endpoint
	c.mu.Unlock()
	if ep == nil {
		found, err := owncloud.Discover(ctx, c.o.HTTP, c.o.Issuer)
		if err != nil {
			return nil, err
		}
		found.AuthStyle = oauth2.AuthStyleInHeader
		if c.o.OwnCloudClientSecret == "" {
			found.AuthStyle = oauth2.AuthStyleInParams
		}
		ep = &found
		c.mu.Lock()
		c.endpoint = ep
		c.mu.Unlock()
	}
	return &oauth2.Config{
		ClientID:     c.o.OwnCloudClientID,
		ClientSecret: c.o.OwnCloudClientSecret,
		Endpoint:     *ep,
		RedirectURL:  c.o.BaseURL + OwnCloudCallbackPath,
		Scopes:       owncloud.Scopes,
	}, nil
}

func (c *Connector) oauthContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, c.o.HTTP)
}

// Client returns an ownCloud client that acts as a person. Its calls fail
// with ErrNotConnected when the person has to connect first.
func (c *Connector) Client(actorID uuid.UUID) *owncloud.Client {
	return c.client(func(ctx context.Context) (string, error) { return c.token(ctx, actorID) })
}

func (c *Connector) client(token func(context.Context) (string, error)) *owncloud.Client {
	return &owncloud.Client{BaseURL: c.o.OwnCloudURL, HTTP: c.o.HTTP, Token: token, UserAgent: c.o.UserAgent}
}

// token returns an access token that is valid for a little while, and
// refreshes it when needed.
func (c *Connector) token(ctx context.Context, actorID uuid.UUID) (string, error) {
	fresh := func(conn *store.Connection) bool { return conn.ExpiresAt.After(c.now().Add(time.Minute)) }
	conn, err := c.o.Store.Connection(ctx, actorID)
	if errors.Is(err, store.ErrNotConnected) {
		return "", ErrNotConnected
	}
	if err != nil {
		return "", err
	}
	if fresh(conn) {
		return conn.AccessToken, nil
	}
	cfg, err := c.ownCloud(ctx)
	if err != nil {
		return "", err
	}
	var token string
	err = c.o.Store.UpdateConnection(ctx, actorID, func(conn *store.Connection) (bool, error) {
		// Another request may have refreshed it in the meantime.
		if fresh(conn) {
			token = conn.AccessToken
			return true, nil
		}
		t, err := cfg.TokenSource(c.oauthContext(ctx), &oauth2.Token{RefreshToken: conn.RefreshToken}).Token()
		if e, ok := errors.AsType[*oauth2.RetrieveError](err); ok && (e.ErrorCode == "invalid_grant" || e.ErrorCode == "invalid_request") {
			// The person was signed out or the token is too old. The provider
			// built into ownCloud says invalid_request where the OAuth
			// specification asks for invalid_grant.
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("connect: refresh the ownCloud token: %w", err)
		}
		token = t.AccessToken
		conn.AccessToken, conn.RefreshToken, conn.ExpiresAt = t.AccessToken, t.RefreshToken, c.expiry(t)
		return true, nil
	})
	switch {
	case errors.Is(err, store.ErrNotConnected), err == nil && token == "":
		return "", ErrNotConnected
	case err != nil:
		return "", err
	}
	return token, nil
}

// expiry is when a token expires. One that doesn't say is only used now.
func (c *Connector) expiry(t *oauth2.Token) time.Time {
	if t.Expiry.IsZero() {
		return c.now()
	}
	return t.Expiry
}

// Account returns what ownCloud calls a person who is connected.
func (c *Connector) Account(ctx context.Context, actorID uuid.UUID) (string, error) {
	conn, err := c.o.Store.Connection(ctx, actorID)
	if errors.Is(err, store.ErrNotConnected) {
		return "", ErrNotConnected
	}
	if err != nil {
		return "", err
	}
	return conn.AccountName, nil
}

// Disconnect forgets a person's ownCloud account in every browser.
func (c *Connector) Disconnect(ctx context.Context, actorID uuid.UUID) error {
	return c.o.Store.DeleteConnection(ctx, actorID)
}

// works reports whether the app can reach ownCloud as a person.
func (c *Connector) works(ctx context.Context, actorID uuid.UUID) bool {
	_, err := c.Client(actorID).Me(ctx)
	return err == nil
}

// identify returns the person who signed in to Meadowboard with a code. The
// app needs nothing else from the grant, so it ends it.
func (c *Connector) identify(ctx context.Context, code, verifier string) (uuid.UUID, error) {
	t, err := c.meadowboard.Exchange(c.oauthContext(ctx), code, oauth2.VerifierOption(verifier), oauth2.SetAuthURLParam("resource", c.resource()))
	if err != nil {
		return uuid.Nil, fmt.Errorf("connect: exchange the Meadowboard code: %w", err)
	}
	defer c.revoke(context.WithoutCancel(ctx), t)
	opts := []meadowboard.Option{meadowboard.WithToken(t.AccessToken), meadowboard.WithHTTPClient(c.o.HTTP)}
	if c.o.UserAgent != "" {
		opts = append(opts, meadowboard.WithUserAgent(c.o.UserAgent))
	}
	client, err := meadowboard.New(c.o.MeadowboardURL+"/v1", opts...)
	if err != nil {
		return uuid.Nil, err
	}
	me, err := client.GetMeWithResponse(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("connect: ask Meadowboard who signed in: %w", err)
	}
	if me.JSON200 == nil || me.JSON200.OnBehalfOf == nil || me.JSON200.OnBehalfOf.Id == uuid.Nil {
		return uuid.Nil, fmt.Errorf("connect: Meadowboard doesn't say who signed in: %s", me.Status())
	}
	return me.JSON200.OnBehalfOf.Id, nil
}

// resource names Meadowboard's API in OAuth requests. It is an https URL
// even for a server that is tried out without https (specs/auth.md).
func (c *Connector) resource() string {
	_, host, _ := strings.Cut(c.o.MeadowboardURL, "://")
	return "https://" + host + "/v1"
}

func (c *Connector) revoke(ctx context.Context, t *oauth2.Token) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	token := t.RefreshToken
	if token == "" {
		token = t.AccessToken
	}
	form := url.Values{"token": {token}, "client_id": {c.o.ClientID}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.o.MeadowboardURL+"/oauth/revoke", strings.NewReader(form.Encode()))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.o.HTTP.Do(req)
	if err != nil {
		c.o.Logger.WarnContext(ctx, "couldn't end a Meadowboard grant", "error", err)
		return
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		c.o.Logger.WarnContext(ctx, "couldn't end a Meadowboard grant", "status", resp.StatusCode)
	}
}

// connectAccount exchanges ownCloud's code and stores the account as the
// person's.
func (c *Connector) connectAccount(ctx context.Context, actorID uuid.UUID, code, verifier string) error {
	cfg, err := c.ownCloud(ctx)
	if err != nil {
		return err
	}
	t, err := cfg.Exchange(c.oauthContext(ctx), code, oauth2.VerifierOption(verifier))
	if err != nil {
		return fmt.Errorf("connect: exchange the ownCloud code: %w", err)
	}
	if t.RefreshToken == "" {
		return errors.New("connect: ownCloud's provider returned no refresh token; may the client use offline_access?")
	}
	name, err := c.client(func(context.Context) (string, error) { return t.AccessToken, nil }).Me(ctx)
	if err != nil {
		return fmt.Errorf("connect: read the ownCloud account: %w", err)
	}
	return c.o.Store.SaveConnection(ctx, store.Connection{
		ActorID: actorID, AccountName: name,
		AccessToken: t.AccessToken, RefreshToken: t.RefreshToken, ExpiresAt: c.expiry(t),
	})
}
