// Package manifest builds the app manifest that Meadowboard fetches when an
// admin installs or updates the app (specs/app-manifest.md in
// meadowboard/server).
package manifest

import (
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/meadowboard/app-owncloud/internal/connect"
	"github.com/meadowboard/app-owncloud/internal/web"
)

// ID is the app's manifest id.
const ID = "com.meadowboard.owncloud"

// Scopes are the scopes the app asks for. Adding attachments is all it does.
var Scopes = []string{"attachments:write"}

// Manifest is the subset of AppManifest the app uses.
type Manifest struct {
	ManifestVersion int       `json:"manifest_version"`
	ID              string    `json:"id"`
	NameKey         string    `json:"name_key"`
	DescriptionKey  string    `json:"description_key"`
	Publisher       Publisher `json:"publisher"`
	Version         string    `json:"version"`
	License         string    `json:"license"`
	BaseURL         string    `json:"base_url"`
	Locales         []string  `json:"locales"`
	Scopes          []string  `json:"scopes"`
	// RedirectURIs are where Meadowboard sends people back to after they
	// signed in to it for the app.
	RedirectURIs []string `json:"redirect_uris"`
	UI           UI       `json:"ui"`
}

// UI is where the app shows up in Meadowboard.
type UI struct {
	AttachmentSource AttachmentSource `json:"attachment_source"`
}

// AttachmentSource adds the app to the ways to attach something to an item.
type AttachmentSource struct {
	LabelKey  string `json:"label_key"`
	PickerURL string `json:"picker_url"`
	// AllowSameOrigin lets the picker keep a person signed in.
	AllowSameOrigin bool `json:"allow_same_origin"`
}

// Publisher says who publishes the app.
type Publisher struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Contact string `json:"contact"`
}

// New returns the manifest of an app served at baseURL, an https URL
// without a query or fragment.
func New(baseURL, version string, locales []string) (*Manifest, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("manifest: base URL %q must be an absolute URL without a query or fragment", baseURL)
	}
	if u.Scheme != "https" {
		return nil, fmt.Errorf("manifest: base URL %q must use https", baseURL)
	}
	return &Manifest{
		ManifestVersion: 1,
		ID:              ID,
		NameKey:         "app.name",
		DescriptionKey:  "app.description",
		Publisher: Publisher{
			Name:    "Meadowboard",
			URL:     "https://meadowboard.com",
			Contact: "hi@meadowboard.com",
		},
		Version:      version,
		License:      "Apache-2.0",
		BaseURL:      baseURL,
		Locales:      locales,
		Scopes:       Scopes,
		RedirectURIs: []string{connect.MeadowboardCallbackPath},
		UI: UI{AttachmentSource: AttachmentSource{
			LabelKey:        "source.label",
			PickerURL:       web.Path,
			AllowSameOrigin: true,
		}},
	}, nil
}

// JSON returns the manifest as served.
func (m *Manifest) JSON() ([]byte, error) {
	return json.MarshalIndent(m, "", "  ")
}
