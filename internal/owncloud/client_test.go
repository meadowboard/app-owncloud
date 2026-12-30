package owncloud

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	space  = "storage$space"
	folder = "storage$space!folder"
	file   = "storage$space!file"
)

const listing = `<d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns">
<d:response><d:href>/dav/spaces/storage$space!folder/</d:href><d:propstat><d:prop><oc:fileid>storage$space!folder</oc:fileid><oc:name>Reports</oc:name><oc:size>9</oc:size><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
<d:response><d:href>/dav/spaces/storage$space!folder/b.pdf</d:href><d:propstat><d:prop><oc:fileid>storage$space!b</oc:fileid><oc:name>b &amp; c.pdf</oc:name><oc:size>7</oc:size><d:getcontenttype>application/pdf; charset=x</d:getcontenttype><d:resourcetype/><d:getlastmodified>Wed, 30 Dec 2026 03:07:16 GMT</d:getlastmodified></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat><d:propstat><d:prop><oc:shareroot/></d:prop><d:status>HTTP/1.1 404 Not Found</d:status></d:propstat></d:response>
<d:response><d:href>/dav/spaces/storage$space!folder/A.txt</d:href><d:propstat><d:prop><oc:fileid>storage$space!a</oc:fileid><oc:name>A.txt</oc:name><d:resourcetype/></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
<d:response><d:href>/dav/spaces/storage$space!folder/z/</d:href><d:propstat><d:prop><oc:fileid>storage$space!z</oc:fileid><oc:name>z</oc:name><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
</d:multistatus>`

// serve answers every request with status and body, and returns the last
// request it saw.
func serve(t *testing.T, status int, body string) (*Client, *http.Request, *string) {
	t.Helper()
	var seen http.Request
	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen, sent = *r, string(b)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL, Token: func(context.Context) (string, error) { return "token", nil }}
	return c, &seen, &sent
}

func TestList_FoldersFirstThenByName(t *testing.T) {
	c, req, _ := serve(t, http.StatusMultiStatus, listing)
	files, more, err := c.List(context.Background(), folder)
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "PROPFIND" || req.URL.Path != "/dav/spaces/"+folder || req.Header.Get("Depth") != "1" || req.Header.Get("Authorization") != "Bearer token" {
		t.Errorf("request = %s %s %v", req.Method, req.URL.Path, req.Header)
	}
	var names []string
	for _, f := range files {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, ","); got != "z,A.txt,b & c.pdf" || more {
		t.Errorf("names = %s, more = %v", got, more)
	}
	pdf := files[2]
	if pdf.MimeType != "application/pdf" || pdf.Size != 7 || pdf.Modified == nil || pdf.Folder {
		t.Errorf("file = %+v", pdf)
	}
	if files[1].MimeType != "application/octet-stream" || files[0].MimeType != "" {
		t.Errorf("types = %q, %q", files[1].MimeType, files[0].MimeType)
	}
}

func TestList_AFileIsNoFolder(t *testing.T) {
	c, _, _ := serve(t, http.StatusMultiStatus, `<d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns"><d:response><d:href>/dav/spaces/x</d:href><d:propstat><d:prop><oc:fileid>storage$space!file</oc:fileid><oc:name>a</oc:name></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
	if _, _, err := c.List(context.Background(), file); !errors.Is(err, ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
	f, err := c.File(context.Background(), file)
	if err != nil || f.ID != file {
		t.Errorf("File = %+v, %v", f, err)
	}
}

func TestIDsCantLeaveThePath(t *testing.T) {
	c, req, _ := serve(t, http.StatusMultiStatus, listing)
	for _, id := range []string{"", ".", "..", "../../graph/v1.0/me", "a/b", "a?b", "a b", "a%2fb", strings.Repeat("a", 600)} {
		if _, err := c.File(context.Background(), id); !errors.Is(err, ErrNotFound) {
			t.Errorf("File(%q) = %v, want ErrNotFound", id, err)
		}
	}
	if req.Method != "" {
		t.Errorf("a request was sent: %s %s", req.Method, req.URL)
	}
}

func TestSearch(t *testing.T) {
	c, req, sent := serve(t, http.StatusMultiStatus, `<d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns">
<d:response><d:href>/dav/spaces/storage$space/Reports%202026/May/%C4%8D1.txt</d:href><d:propstat><d:prop><oc:fileid>storage$space!1</oc:fileid><oc:name>č1.txt</oc:name></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
<d:response><d:href>/dav/spaces/jail!share/c1.txt</d:href><d:propstat><d:prop><oc:fileid>storage$other!2</oc:fileid><oc:name>c1.txt</oc:name><oc:shareroot>/Shared stuff</oc:shareroot></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
<d:response><d:href>/dav/spaces/storage$space/top.txt</d:href><d:propstat><d:prop><oc:fileid>storage$space!3</oc:fileid><oc:name>top.txt</oc:name></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
</d:multistatus>`)
	files, err := c.Search(context.Background(), ` may "<1>*" `, 2)
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "REPORT" || req.URL.Path != "/dav/spaces" {
		t.Errorf("request = %s %s", req.Method, req.URL.Path)
	}
	var body struct {
		Pattern string `xml:"search>pattern"`
		Limit   int    `xml:"search>limit"`
	}
	if err := xml.Unmarshal([]byte(*sent), &body); err != nil {
		t.Fatalf("the query isn't XML: %v\n%s", err, *sent)
	}
	if body.Pattern != `name:"*may*" AND name:"*<1>*"` || body.Limit != 2 {
		t.Errorf("query = %+v", body)
	}
	if len(files) != 2 || files[0].Path != "Reports 2026/May" || files[1].Path != "Shared stuff" {
		t.Errorf("files = %+v", files)
	}
}

func TestSearch_WithoutWordsAsksNothing(t *testing.T) {
	c, req, _ := serve(t, http.StatusInternalServerError, "")
	files, err := c.Search(context.Background(), ` "" ** `, 10)
	if err != nil || len(files) != 0 || req.Method != "" {
		t.Errorf("Search = %v, %v after %q", files, err, req.Method)
	}
}

func TestSpaces(t *testing.T) {
	c, _, _ := serve(t, http.StatusOK, `{"value":[
		{"id":"s$zoo","name":"Zoo","driveType":"project","root":{}},
		{"id":"j$j","name":"Shares","driveType":"virtual","root":{}},
		{"id":"j$j!m","name":"Mounted","driveType":"mountpoint","root":{}},
		{"id":"s$gone","name":"Gone","driveType":"project","root":{"deleted":{"state":"trashed"}}},
		{"id":"s$ads","name":"ads","driveType":"project","root":{}},
		{"id":"p$me","name":"Marie","driveType":"personal","root":{}}]}`)
	spaces, err := c.Spaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range spaces {
		got = append(got, string(s.Kind)+":"+s.Name)
	}
	if s := strings.Join(got, ","); s != "personal:Marie,shared:Shares,project:ads,project:Zoo" {
		t.Errorf("spaces = %s", s)
	}
}

func TestErrors(t *testing.T) {
	for status, want := range map[int]error{
		http.StatusUnauthorized: ErrUnauthorized,
		http.StatusNotFound:     ErrNotFound,
		http.StatusForbidden:    ErrNotFound,
	} {
		c, _, _ := serve(t, status, "")
		if _, err := c.File(context.Background(), file); !errors.Is(err, want) {
			t.Errorf("%d: error = %v, want %v", status, err, want)
		}
	}
	c, _, _ := serve(t, http.StatusBadGateway, "")
	if _, err := c.File(context.Background(), file); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("502: error = %v", err)
	}
}

func TestLink(t *testing.T) {
	c := &Client{BaseURL: "https://cloud.example.com"}
	if got := c.Link(file); got != "https://cloud.example.com/f/storage$space%21file" {
		t.Errorf("Link = %s", got)
	}
}

func TestDiscover(t *testing.T) {
	var doc string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/realm/.well-known/openid-configuration" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, strings.ReplaceAll(doc, "SELF", "https://"+r.Host)) //nolint:gosec // a test server
	}))
	defer srv.Close()
	issuer := srv.URL + "/realm/"
	doc = `{"issuer":"SELF/realm/","authorization_endpoint":"https://id.example.com/auth","token_endpoint":"https://id.example.com/token"}`
	ep, err := Discover(context.Background(), srv.Client(), issuer)
	if err != nil || ep.AuthURL != "https://id.example.com/auth" || ep.TokenURL != "https://id.example.com/token" {
		t.Errorf("Discover = %+v, %v", ep, err)
	}
	for name, bad := range map[string]string{
		"another issuer":   `{"issuer":"https://evil.example.com","authorization_endpoint":"https://a","token_endpoint":"https://b"}`,
		"a plain endpoint": `{"issuer":"SELF/realm/","authorization_endpoint":"https://a","token_endpoint":"http://b"}`,
	} {
		doc = bad
		if _, err := Discover(context.Background(), srv.Client(), issuer); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
