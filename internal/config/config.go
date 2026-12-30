// Package config reads the app's configuration from the environment.
package config

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Config is the app's configuration.
type Config struct {
	// BaseURL is the https URL that Meadowboard and people's browsers reach
	// the app at.
	BaseURL string
	// Addr is the address to listen on.
	Addr string

	// Install is nil until the app has been installed and given its
	// credentials; until then the app only serves its manifest.
	Install *Install
}

// Install is what the app needs to attach files.
type Install struct {
	// MeadowboardURL is the workspace's URL, without a trailing slash.
	MeadowboardURL string
	ClientID       string
	ClientSecret   string
	// SigningSecret signs Meadowboard's calls of the app's tools.
	SigningSecret string
	DatabaseURL   string
	// SecretKey encrypts ownCloud tokens in the database. 32 bytes.
	SecretKey []byte

	// OwnCloudURL is the ownCloud's URL, without a trailing slash.
	OwnCloudURL string
	// Issuer is the OpenID Connect provider ownCloud uses. ownCloud's
	// built-in one is at OwnCloudURL.
	Issuer               string
	OwnCloudClientID     string
	OwnCloudClientSecret string
}

// Load reads the configuration with getenv, usually os.Getenv.
func Load(getenv func(string) string) (*Config, error) {
	c := &Config{
		BaseURL: strings.TrimSuffix(getenv("MEADOWBOARD_OWNCLOUD_BASE_URL"), "/"),
		Addr:    getenv("MEADOWBOARD_OWNCLOUD_ADDR"),
	}
	if c.Addr == "" {
		c.Addr = ":8080"
	}
	if getenv("MEADOWBOARD_CLIENT_ID") == "" {
		return c, nil
	}
	in := &Install{
		ClientID:             getenv("MEADOWBOARD_CLIENT_ID"),
		ClientSecret:         getenv("MEADOWBOARD_CLIENT_SECRET"),
		SigningSecret:        getenv("MEADOWBOARD_SIGNING_SECRET"),
		DatabaseURL:          getenv("DATABASE_URL"),
		OwnCloudClientID:     getenv("OWNCLOUD_CLIENT_ID"),
		OwnCloudClientSecret: getenv("OWNCLOUD_CLIENT_SECRET"),
	}
	var missing []string
	for _, name := range []string{
		"DATABASE_URL",
		"MEADOWBOARD_CLIENT_SECRET",
		"MEADOWBOARD_OWNCLOUD_SECRET_KEY",
		"MEADOWBOARD_SIGNING_SECRET",
		"MEADOWBOARD_URL",
		"OWNCLOUD_CLIENT_ID",
		"OWNCLOUD_URL",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	if len(missing) > 0 {
		return nil, fmt.Errorf("config: MEADOWBOARD_CLIENT_ID is set, so these are needed too: %s", strings.Join(missing, ", "))
	}
	key, err := base64.StdEncoding.DecodeString(getenv("MEADOWBOARD_OWNCLOUD_SECRET_KEY"))
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("config: MEADOWBOARD_OWNCLOUD_SECRET_KEY must be 32 random bytes in base64, such as from `openssl rand -base64 32`")
	}
	in.SecretKey = key
	// A workspace is a whole host: its origin is the only one the picker
	// answers. Plain http is for trying the app out.
	if in.MeadowboardURL, err = baseURL("MEADOWBOARD_URL", getenv("MEADOWBOARD_URL"), "http", "https"); err != nil {
		return nil, err
	}
	if u, _ := url.Parse(in.MeadowboardURL); u.Path != "" {
		return nil, fmt.Errorf("config: MEADOWBOARD_URL %q must not have a path", in.MeadowboardURL)
	}
	// Meadowboard accepts only https links as attachments.
	if in.OwnCloudURL, err = baseURL("OWNCLOUD_URL", getenv("OWNCLOUD_URL"), "https"); err != nil {
		return nil, err
	}
	in.Issuer = in.OwnCloudURL
	if v := getenv("OWNCLOUD_OIDC_ISSUER"); v != "" {
		if _, err = baseURL("OWNCLOUD_OIDC_ISSUER", v, "https"); err != nil {
			return nil, err
		}
		// An issuer is compared as it is written, so keep its slash.
		in.Issuer = v
	}
	c.Install = in
	return c, nil
}

func baseURL(name, v string, schemes ...string) (string, error) {
	u, err := url.Parse(v)
	if err != nil || !slices.Contains(schemes, u.Scheme) || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("config: %s %q must be an %s URL without a query", name, v, schemes[len(schemes)-1])
	}
	return strings.TrimSuffix(v, "/"), nil
}
