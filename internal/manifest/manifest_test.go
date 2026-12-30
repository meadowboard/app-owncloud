package manifest

import (
	"testing"

	"github.com/meadowboard/app-owncloud/internal/spectest"
	"github.com/meadowboard/app-owncloud/locales"
)

func build(t *testing.T) (*Manifest, *locales.Catalog) {
	t.Helper()
	cat, err := locales.Load()
	if err != nil {
		t.Fatal(err)
	}
	m, err := New("https://owncloud-app.example.com", "1.2.3", cat.Locales())
	if err != nil {
		t.Fatal(err)
	}
	return m, cat
}

func TestNew_MatchesTheSpecs(t *testing.T) {
	m, _ := build(t)
	spectest.Validate(t, "AppManifest", m)
}

func TestNew_EveryMessageKeyIsInTheEnglishCatalogue(t *testing.T) {
	m, cat := build(t)
	keys := []string{m.NameKey, m.DescriptionKey, m.UI.AttachmentSource.LabelKey}
	for _, tool := range m.MCPTools {
		keys = append(keys, tool.DescriptionKey)
	}
	for _, k := range keys {
		if !cat.Has(k) {
			t.Errorf("en.json has no message for %q", k)
		}
	}
}

func TestNew_RejectsBaseURLsMeadowboardWontAccept(t *testing.T) {
	for _, u := range []string{
		"",
		"owncloud-app.example.com",
		"http://owncloud-app.example.com",
		"https://owncloud-app.example.com/?a=b",
		"https://owncloud-app.example.com/#top",
	} {
		if _, err := New(u, "1.0.0", []string{"en"}); err == nil {
			t.Errorf("New(%q) succeeded, want an error", u)
		}
	}
}
