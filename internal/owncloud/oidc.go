package owncloud

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/oauth2"
)

// Scopes are what the app asks ownCloud's OpenID Connect provider for.
// offline_access keeps a person connected without signing in again.
var Scopes = []string{"openid", "profile", "email", "offline_access"}

// Discover reads where the OpenID Connect provider at issuer signs people
// in and issues tokens.
func Discover(ctx context.Context, hc *http.Client, issuer string) (oauth2.Endpoint, error) {
	fail := func(err error) (oauth2.Endpoint, error) {
		return oauth2.Endpoint{}, fmt.Errorf("owncloud: OpenID Connect discovery at %s: %w", issuer, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return fail(err)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fail(fmt.Errorf("answered %s", resp.Status))
	}
	var doc struct {
		Issuer   string `json:"issuer"`
		AuthURL  string `json:"authorization_endpoint"`
		TokenURL string `json:"token_endpoint"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return fail(err)
	}
	if doc.Issuer != issuer {
		return fail(fmt.Errorf("the provider calls itself %q", doc.Issuer))
	}
	for _, v := range []string{doc.AuthURL, doc.TokenURL} {
		if u, err := url.Parse(v); err != nil || u.Scheme != "https" || u.Host == "" {
			return fail(fmt.Errorf("the endpoint %q isn't an https URL", v))
		}
	}
	return oauth2.Endpoint{AuthURL: doc.AuthURL, TokenURL: doc.TokenURL}, nil
}
