package web

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/meadowboard/app-owncloud/internal/connect"
	"github.com/meadowboard/app-owncloud/internal/owncloud"
	"github.com/meadowboard/app-owncloud/internal/spectest"
	"github.com/meadowboard/app-owncloud/locales"
)

var ada = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000a1")

const (
	report = `<d:response><d:href>/dav/spaces/s$1%21top/Reports/may.pdf</d:href><d:propstat><d:status>HTTP/1.1 200 OK</d:status><d:prop>` +
		`<oc:fileid>s$1!may</oc:fileid><oc:name>may.pdf</oc:name><d:getcontenttype>application/pdf</d:getcontenttype><d:resourcetype/></d:prop></d:propstat></d:response>`
	folder = `<d:response><d:href>/dav/spaces/s$1%21top/Reports/</d:href><d:propstat><d:status>HTTP/1.1 200 OK</d:status><d:prop>` +
		`<oc:fileid>s$1!reports</oc:fileid><oc:name>Reports</oc:name><d:resourcetype><d:collection/></d:resourcetype></d:prop></d:propstat></d:response>`
)

func multistatus(responses ...string) string {
	return `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns">` + strings.Join(responses, "") + `</d:multistatus>`
}

// people is one person, Ada, with the session "ada".
type people struct {
	ownCloud     string
	connected    bool
	disconnected []uuid.UUID
}

func (p *people) Person(r *http.Request) (uuid.UUID, bool, error) {
	return ada, r.Header.Get("Authorization") == "Bearer ada", nil
}

func (p *people) Client(actorID uuid.UUID) *owncloud.Client {
	return &owncloud.Client{BaseURL: p.ownCloud, Token: func(context.Context) (string, error) {
		if !p.connected {
			return "", connect.ErrNotConnected
		}
		return "token-of-" + actorID.String(), nil
	}}
}

func (p *people) Account(context.Context, uuid.UUID) (string, error) {
	if !p.connected {
		return "", connect.ErrNotConnected
	}
	return "Ada Lovelace", nil
}

func (p *people) Disconnect(_ context.Context, actorID uuid.UUID) error {
	p.disconnected = append(p.disconnected, actorID)
	return nil
}

func serve(t *testing.T, ownCloud http.HandlerFunc) (*people, *http.ServeMux) {
	t.Helper()
	oc := httptest.NewServer(ownCloud)
	t.Cleanup(oc.Close)
	p := &people{ownCloud: oc.URL, connected: true}
	s, err := New(Options{Workspace: "https://Acme.example:443", People: p, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Handle(mux)
	return p, mux
}

func call(mux *http.ServeMux, method, path, session string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	if session != "" {
		r.Header.Set("Authorization", "Bearer "+session)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestPage_OnlyTheWorkspaceMayShowIt(t *testing.T) {
	_, mux := serve(t, http.NotFound)
	w := call(mux, http.MethodGet, Path, "")
	if w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.HasSuffix(csp, "; frame-ancestors https://acme.example") || !strings.HasPrefix(csp, "default-src 'none'; ") {
		t.Errorf("Content-Security-Policy: %s", csp)
	}
	if !strings.Contains(w.Body.String(), `data-workspace="https://acme.example"`) {
		t.Error("the page doesn't say which workspace it answers")
	}
	for _, m := range regexp.MustCompile(`(?:src|href)="(static/[^"]+)"`).FindAllStringSubmatch(w.Body.String(), -1) {
		if got := call(mux, http.MethodGet, "/ui/"+m[1], ""); got.Code != http.StatusOK {
			t.Errorf("GET /ui/%s = %d", m[1], got.Code)
		}
	}
}

func TestAPI_NeedsASession(t *testing.T) {
	_, mux := serve(t, func(http.ResponseWriter, *http.Request) { t.Error("ownCloud was asked") })
	for _, path := range []string{"session", "spaces", "files?folder=a", "files/a", "search?q=a"} {
		if w := call(mux, http.MethodGet, "/ui/api/"+path, "someone-else"); w.Code != http.StatusUnauthorized {
			t.Errorf("GET %s = %d", path, w.Code)
		}
	}
	if w := call(mux, http.MethodDelete, "/ui/api/connection", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("DELETE connection = %d", w.Code)
	}
}

func TestAPI(t *testing.T) {
	_, mux := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token-of-"+ada.String() {
			t.Errorf("%s %s isn't Ada's request", r.Method, r.URL)
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /graph/v1.0/me/drives":
			_, _ = io.WriteString(w, `{"value":[{"id":"s$1!top","name":"Ada","driveType":"personal"}]}`)
		case "PROPFIND /dav/spaces/s$1!reports":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = io.WriteString(w, multistatus(folder, report))
		case "PROPFIND /dav/spaces/jail!may", "REPORT /dav/spaces":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = io.WriteString(w, multistatus(report))
		case "PROPFIND /dav/spaces/old":
			w.WriteHeader(http.StatusUnauthorized)
		case "PROPFIND /dav/spaces/broken":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	})
	for path, want := range map[string]struct {
		status int
		body   string
	}{
		"session":                   {200, `{"actor_id":"` + ada.String() + `","account":"Ada Lovelace"}`},
		"spaces":                    {200, `{"spaces":[{"id":"s$1!top","name":"Ada","kind":"personal"}]}`},
		"files?folder=s$1!reports":  {200, `{"files":[{"id":"s$1!may","name":"may.pdf","folder":false,"mime_type":"application/pdf","size":0,"path":"Reports"}],"more":false}`},
		"search?q=may":              {200, `{"files":[{"id":"s$1!may","name":"may.pdf","folder":false,"mime_type":"application/pdf","size":0,"path":"Reports"}],"more":false}`},
		"files?folder=s$1!gone":     {404, `{"error":"not_found"}`},
		"files?folder=../../graph":  {404, `{"error":"not_found"}`},
		"files/s$1!reports":         {404, `{"error":"not_found"}`},
		"files?folder=old":          {401, `{"error":"not_connected"}`},
		"files?folder=broken":       {502, `{"error":"unavailable"}`},
		"files?folder=s$1!may&x=%1": {404, `{"error":"not_found"}`},
	} {
		w := call(mux, http.MethodGet, "/ui/api/"+path, "ada")
		if got := strings.TrimSpace(w.Body.String()); w.Code != want.status || got != want.body {
			t.Errorf("GET %s = %d %s\nwant %d %s", path, w.Code, got, want.status, want.body)
		}
	}
}

// A file has another id where it is shared with a person than for everyone
// else. The link has to work for everyone.
func TestFile_LinksToTheIDThatIsTheSameForEveryone(t *testing.T) {
	p, mux := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, multistatus(report))
	})
	// Meadowboard takes only https links.
	inner := p.ownCloud
	w := call(mux, http.MethodGet, "/ui/api/files/jail!may", "ada")
	var got map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["url"] != inner+"/f/s$1%21may" && got["url"] != inner+"/f/s$1!may" {
		t.Errorf("url = %s", got["url"])
	}
	got["url"] = strings.Replace(got["url"], "http://", "https://", 1)
	spectest.Validate(t, "AppBridgeAttachmentPick", got)
}

func TestDisconnect(t *testing.T) {
	p, mux := serve(t, http.NotFound)
	if w := call(mux, http.MethodDelete, "/ui/api/connection", "ada"); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	if len(p.disconnected) != 1 || p.disconnected[0] != ada {
		t.Errorf("disconnected %v", p.disconnected)
	}
	p.connected = false
	if w := call(mux, http.MethodGet, "/ui/api/session", "ada"); w.Code != http.StatusUnauthorized {
		t.Errorf("without a connection: %d", w.Code)
	}
}

// Every message the picker asks for exists.
func TestPicker_MessagesAreInTheEnglishCatalogue(t *testing.T) {
	cat, err := locales.Load()
	if err != nil {
		t.Fatal(err)
	}
	js, err := os.ReadFile("static/picker.js")
	if err != nil {
		t.Fatal(err)
	}
	keys := regexp.MustCompile(`'((?:picker|app)\.[A-Za-z.]+)'`).FindAllSubmatch(js, -1)
	if len(keys) < 15 {
		t.Fatalf("found only %d keys", len(keys))
	}
	for _, k := range append(keys, [][]byte{nil, []byte("picker.error.notFound")}, [][]byte{nil, []byte("picker.error.unavailable")}) {
		if !cat.Has(string(k[1])) {
			t.Errorf("en.json has no message for %q", k[1])
		}
	}
}
