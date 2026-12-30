// Package manifest builds the app manifest that Meadowboard fetches when an
// admin installs or updates the app (specs/app-manifest.md in
// meadowboard/server).
package manifest

import (
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/meadowboard/app-owncloud/internal/connect"
	"github.com/meadowboard/app-owncloud/internal/owncloud"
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

	MCPToolPrefix string `json:"mcp_tool_prefix"`
	MCPTools      []Tool `json:"mcp_tools"`
}

// Tool is an MCP tool the app offers agents through Meadowboard's MCP
// server.
type Tool struct {
	Name           string         `json:"name"`
	DescriptionKey string         `json:"description_key"`
	InputSchema    map[string]any `json:"input_schema"`
	Endpoint       string         `json:"endpoint"`
	// ActForCaller gives a call an access token with the caller's access.
	ActForCaller bool `json:"act_for_caller"`
}

// ToolPrefix prefixes the app's tool names for agents:
// owncloud__search_files.
const ToolPrefix = "owncloud"

// The app's tools, all served at ToolsPath.
const (
	ToolSearchFiles = "search_files"
	ToolAttachFile  = "attach_file"

	ToolsPath = "/mcp/tools"
)

func tools() []Tool {
	tool := func(name string, actForCaller bool, props map[string]any, required ...string) Tool {
		return Tool{
			Name:           name,
			DescriptionKey: "tools." + name + ".description",
			InputSchema:    map[string]any{"type": "object", "additionalProperties": false, "required": required, "properties": props},
			Endpoint:       ToolsPath,
			ActForCaller:   actForCaller,
		}
	}
	return []Tool{
		// A search reads nothing in Meadowboard, so it gets no access.
		tool(ToolSearchFiles, false, map[string]any{
			"query": map[string]any{"type": "string", "minLength": 1, "maxLength": 200, "description": "Words from the file's name, such as \"invoice may\"."},
			"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": owncloud.MaxResults, "default": 20, "description": "The most files to return."},
		}, "query"),
		tool(ToolAttachFile, true, map[string]any{
			"item_id": map[string]any{"type": "string", "format": "uuid", "description": "The item's id."},
			"file_id": map[string]any{"type": "string", "minLength": 1, "maxLength": 512, "description": "The file's id, from search_files."},
		}, "item_id", "file_id"),
	}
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
		MCPToolPrefix: ToolPrefix,
		MCPTools:      tools(),
	}, nil
}

// JSON returns the manifest as served.
func (m *Manifest) JSON() ([]byte, error) {
	return json.MarshalIndent(m, "", "  ")
}
