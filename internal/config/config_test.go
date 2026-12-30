package config

import (
	"bytes"
	"encoding/base64"
	"maps"
	"strings"
	"testing"
)

var full = map[string]string{
	"MEADOWBOARD_OWNCLOUD_BASE_URL":   "https://owncloud-app.example.com/",
	"MEADOWBOARD_URL":                 "https://acme.example.com/",
	"MEADOWBOARD_CLIENT_ID":           "id",
	"MEADOWBOARD_CLIENT_SECRET":       "secret",
	"MEADOWBOARD_SIGNING_SECRET":      "whsec_x",
	"MEADOWBOARD_OWNCLOUD_SECRET_KEY": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)),
	"DATABASE_URL":                    "postgres://db/app",
	"OWNCLOUD_URL":                    "https://cloud.example.com/",
	"OWNCLOUD_CLIENT_ID":              "meadowboard",
}

func load(change map[string]string) (*Config, error) {
	env := maps.Clone(full)
	maps.Copy(env, change)
	return Load(func(k string) string { return env[k] })
}

func TestLoad_BeforeTheInstall(t *testing.T) {
	c, err := Load(func(k string) string {
		return map[string]string{"MEADOWBOARD_OWNCLOUD_BASE_URL": "https://owncloud-app.example.com"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Install != nil || c.Addr != ":8080" || c.BaseURL != "https://owncloud-app.example.com" {
		t.Errorf("config = %+v", c)
	}
}

func TestLoad_Installed(t *testing.T) {
	c, err := load(nil)
	if err != nil {
		t.Fatal(err)
	}
	in := c.Install
	if c.BaseURL != "https://owncloud-app.example.com" || in.MeadowboardURL != "https://acme.example.com" ||
		in.OwnCloudURL != "https://cloud.example.com" || in.Issuer != "https://cloud.example.com" || len(in.SecretKey) != 32 {
		t.Errorf("config = %+v, install = %+v", c, in)
	}
	c, err = load(map[string]string{"OWNCLOUD_OIDC_ISSUER": "https://id.example.com/realms/acme/"})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Install.Issuer; got != "https://id.example.com/realms/acme/" {
		t.Errorf("issuer = %q, want it as written", got)
	}
}

func TestLoad_Refuses(t *testing.T) {
	for name, tc := range map[string]struct {
		change map[string]string
		want   string
	}{
		"missing settings":     {map[string]string{"DATABASE_URL": "", "OWNCLOUD_URL": ""}, "DATABASE_URL, OWNCLOUD_URL"},
		"a short key":          {map[string]string{"MEADOWBOARD_OWNCLOUD_SECRET_KEY": "c2hvcnQ="}, "SECRET_KEY"}, //nolint:gosec // not a key
		"a workspace path":     {map[string]string{"MEADOWBOARD_URL": "https://acme.example.com/v1"}, "MEADOWBOARD_URL"},
		"ownCloud over http":   {map[string]string{"OWNCLOUD_URL": "http://cloud.example.com"}, "OWNCLOUD_URL"},
		"an issuer over http":  {map[string]string{"OWNCLOUD_OIDC_ISSUER": "http://id.example.com"}, "OWNCLOUD_OIDC_ISSUER"},
		"credentials in a URL": {map[string]string{"OWNCLOUD_URL": "https://a:b@cloud.example.com"}, "OWNCLOUD_URL"}, //nolint:gosec // made up
	} {
		if _, err := load(tc.change); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want it to name %s", name, err, tc.want)
		}
	}
}
