package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	ocisImage    = "owncloud/ocis:9.0.0"
	clientID     = "meadowboard"
	clientSecret = "e2e-client-secret" //nolint:gosec // a test value for the test's own ownCloud
)

// The people of ownCloud's demo.
var (
	einstein = ocisUser{"einstein", "relativity"}
	marie    = ocisUser{"marie", "radioactivity"}
)

type ocisUser struct{ name, password string }

// OCIS is a running ownCloud Infinite Scale with its demo users.
type OCIS struct {
	URL  string
	http *http.Client
}

// StartOCIS starts ownCloud with an OAuth client for the app. Its access
// tokens expire within seconds, so the app refreshes them all the time.
func (s *Stack) StartOCIS(t *testing.T, redirectURI string) *OCIS {
	t.Helper()
	port := freePort(t)
	o := &OCIS{URL: "https://127.0.0.1:" + port, http: s.HTTPClient()}
	idp, err := json.Marshal(map[string]any{"clients": []map[string]any{
		{"id": "web", "name": "ownCloud Web app", "trusted": true, "redirect_uris": []string{o.URL + "/"}, "origins": []string{o.URL}},
		{"id": clientID, "name": "Meadowboard", "secret": clientSecret, "redirect_uris": []string{redirectURI}, "application_type": "web"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	// JSON is YAML.
	idpFile := filepath.Join(s.dir, "idp.yaml")
	if err := os.WriteFile(idpFile, idp, 0o644); err != nil { //nolint:gosec // the container reads it as another user
		t.Fatal(err)
	}
	image := os.Getenv("MEADOWBOARD_E2E_OCIS_IMAGE")
	if image == "" {
		image = ocisImage
	}
	out, err := exec.Command("docker", "run", "-d", "-p", "127.0.0.1:"+port+":"+port, //nolint:gosec // the test's own arguments
		"-v", idpFile+":/etc/ocis/idp.yaml:ro",
		"-v", filepath.Join(s.dir, certFile)+":/certs/cert.pem:ro",
		"-v", filepath.Join(s.dir, keyFile)+":/certs/key.pem:ro",
		"-e", "OCIS_URL="+o.URL,
		"-e", "OCIS_INSECURE=true",
		"-e", "OCIS_LOG_LEVEL=warn",
		"-e", "PROXY_HTTP_ADDR=0.0.0.0:"+port,
		"-e", "PROXY_TRANSPORT_TLS_CERT=/certs/cert.pem",
		"-e", "PROXY_TRANSPORT_TLS_KEY=/certs/key.pem",
		"-e", "PROXY_ENABLE_BASIC_AUTH=true", // for the test's own requests
		"-e", "IDM_CREATE_DEMO_USERS=true",
		"-e", "IDP_ACCESS_TOKEN_EXPIRATION=10",
		"--entrypoint", "sh", image, "-c", "ocis init --insecure true >/dev/null && exec ocis server",
	).Output()
	if err != nil {
		t.Fatalf("start ownCloud: %v", err)
	}
	container := strings.TrimSpace(string(out))
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := exec.Command("docker", "logs", "--tail", "60", container).CombinedOutput() //nolint:gosec // the container started above
			t.Logf("ownCloud's log:\n%s", logs)
		}
		_ = exec.Command("docker", "rm", "-f", container).Run() //nolint:gosec // as above
	})
	waitFor(t, 2*time.Minute, "ownCloud to sign its demo users in", func() bool {
		for _, u := range []ocisUser{einstein, marie} {
			if status, _ := o.try(u, http.MethodGet, "/graph/v1.0/me/drives", nil, ""); status != http.StatusOK {
				return false
			}
		}
		return true
	})
	// ownCloud makes its search index on the first search, and answers 500
	// while an upload is making it as well.
	waitFor(t, 30*time.Second, "ownCloud's search", func() bool {
		status, _ := o.search(einstein, "a")
		return status == http.StatusMultiStatus
	})
	return o
}

// waitForIndex waits until a search finds a file. It asks seldom, because
// ownCloud can't add to its index while it searches in it.
func (o *OCIS) waitForIndex(t *testing.T, u ocisUser, name string) {
	t.Helper()
	for range 15 {
		time.Sleep(2 * time.Second)
		if _, found := o.search(u, name); found {
			return
		}
	}
	t.Fatalf("ownCloud's search doesn't find %s", name)
}

func (o *OCIS) search(u ocisUser, name string) (status int, found bool) {
	status, raw := o.try(u, "REPORT", "/dav/spaces", nil,
		`<?xml version="1.0"?><oc:search-files xmlns:oc="http://owncloud.org/ns"><oc:search><oc:pattern>name:"`+name+`"</oc:pattern></oc:search></oc:search-files>`)
	return status, strings.Contains(string(raw), "<oc:name>"+name+"<")
}

func (o *OCIS) try(u ocisUser, method, path string, header http.Header, body string) (int, []byte) {
	req, err := http.NewRequest(method, o.URL+path, strings.NewReader(body))
	if err != nil {
		return 0, nil
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.SetBasicAuth(u.name, u.password)
	resp, err := o.http.Do(req)
	if err != nil {
		return 0, nil
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func (o *OCIS) do(t *testing.T, u ocisUser, method, path string, header http.Header, body string, want int) []byte {
	t.Helper()
	status, raw := o.try(u, method, path, header, body)
	if status != want {
		t.Fatalf("ownCloud: %s %s as %s: %d, want %d: %s", method, path, u.name, status, want, raw)
	}
	return raw
}

// home returns the id of a person's own space.
func (o *OCIS) home(t *testing.T, u ocisUser) string {
	t.Helper()
	var drives struct {
		Value []struct{ ID, DriveType string }
	}
	if err := json.Unmarshal(o.do(t, u, http.MethodGet, "/graph/v1.0/me/drives", nil, "", http.StatusOK), &drives); err != nil {
		t.Fatal(err)
	}
	for _, d := range drives.Value {
		if d.DriveType == "personal" {
			return d.ID
		}
	}
	t.Fatalf("%s has no space of their own", u.name)
	return ""
}

// share lets marie read a file or folder of einstein's.
func (o *OCIS) share(t *testing.T, space, id string) {
	t.Helper()
	var user, roles struct {
		Value []struct{ ID, DisplayName string }
	}
	if err := json.Unmarshal(o.do(t, einstein, http.MethodGet, "/graph/v1.0/users?$search=marie", nil, "", http.StatusOK), &user); err != nil || len(user.Value) != 1 {
		t.Fatalf("find marie: %v %+v", err, user)
	}
	raw := o.do(t, einstein, http.MethodGet, "/graph/v1beta1/roleManagement/permissions/roleDefinitions", nil, "", http.StatusOK)
	if err := json.Unmarshal(raw, &roles.Value); err != nil {
		t.Fatal(err)
	}
	role := ""
	for _, r := range roles.Value {
		if r.DisplayName == "Can view" {
			role = r.ID
			break
		}
	}
	body := fmt.Sprintf(`{"recipients":[{"objectId":%q,"@libre.graph.recipient.type":"user"}],"roles":[%q]}`, user.Value[0].ID, role)
	o.do(t, einstein, http.MethodPost, "/graph/v1beta1/drives/"+url.PathEscape(space)+"/items/"+url.PathEscape(id)+"/invite",
		http.Header{"Content-Type": {"application/json"}}, body, http.StatusOK)
}

// Browser is one person's browser: their session at Meadowboard, and the
// cookies of the app and of ownCloud.
type Browser struct {
	mb   *Session
	http *http.Client
}

func (s *Stack) Browser(t *testing.T, mb *Session) *Browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := s.HTTPClient()
	c.Jar = jar
	c.Timeout = 30 * time.Second
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Browser{mb: mb, http: c}
}

// get opens an address and returns where it leads and what it shows.
func (b *Browser) get(t *testing.T, address string) (location *url.URL, body string) {
	t.Helper()
	resp, err := b.http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		t.Fatalf("GET %s: %s\n%s", address, resp.Status, raw)
	}
	location, err = resp.Location()
	if err != nil {
		location = nil
	}
	return location, string(raw)
}

// approve goes through Meadowboard's sign-in from the address the app
// leads to, like the web client's consent page, and returns the address
// back to the app.
func (b *Browser) approve(t *testing.T, address *url.URL) string {
	t.Helper()
	consent, body := b.get(t, address.String())
	if consent == nil || consent.Query().Get("request") == "" {
		t.Fatalf("Meadowboard doesn't ask for consent: %v %s", consent, body)
	}
	var back struct {
		RedirectTo string `json:"redirect_to"`
	}
	b.mb.Do(t, http.MethodPost, "/v1/oauth/requests/"+consent.Query().Get("request")+"/approve", map[string]any{"scopes": scopes}, &back, http.StatusOK)
	return back.RedirectTo
}

// signIn goes through ownCloud's sign-in and consent the way its own page
// does, and returns the address back to the app.
func (b *Browser) signIn(t *testing.T, o *OCIS, address *url.URL, u ocisUser) string {
	t.Helper()
	b.get(t, address.String())
	q := address.Query()
	hello := map[string]any{"flow": "oidc"}
	for _, k := range []string{"scope", "client_id", "redirect_uri", "prompt"} {
		hello[k] = q.Get(k)
	}
	b.identifier(t, o, "logon", map[string]any{"params": []string{u.name, u.password, "1"}, "hello": hello, "state": "s1"})
	hello["state"] = "s2"
	next := b.identifier(t, o, "hello", hello)
	if next["next"] != "consent" {
		t.Fatalf("ownCloud doesn't ask for consent: %v", next)
	}
	allowed := []string{}
	granted, _ := next["scopes"].(map[string]any)
	for name := range granted {
		allowed = append(allowed, name)
	}
	b.identifier(t, o, "consent", map[string]any{"allow": true, "scope": strings.Join(allowed, " "), "client_id": q.Get("client_id"),
		"redirect_uri": q.Get("redirect_uri"), "ref": q.Get("state"), "flow_nonce": q.Get("nonce"), "state": "s3"})
	q.Set("prompt", "none")
	q.Set("konnect", "s3")
	again := *address
	if to, _ := next["continue_uri"].(string); to != "" {
		if parsed, err := url.Parse(to); err == nil {
			again = *address.ResolveReference(parsed)
		}
	}
	again.RawQuery = q.Encode()
	back, body := b.get(t, again.String())
	if back == nil || back.Query().Get("code") == "" {
		t.Fatalf("ownCloud doesn't send the person back with a code: %v %s", back, body)
	}
	return back.String()
}

func (b *Browser) identifier(t *testing.T, o *OCIS, call string, body any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, o.URL+"/signin/v1/identifier/_/"+call, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Kopano-Konnect-XSRF", "1")
	req.Header.Set("Referer", o.URL+"/signin/v1/identifier")
	req.Header.Set("Origin", o.URL)
	resp, err := b.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out := map[string]any{}
	answer, _ := io.ReadAll(resp.Body)
	if err := json.Unmarshal(answer, &out); err != nil || resp.StatusCode != http.StatusOK || out["success"] != true {
		t.Fatalf("ownCloud's sign-in: %s: %s %s", call, resp.Status, answer)
	}
	return out
}
