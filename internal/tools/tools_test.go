package tools

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/meadowboard/sdk-go/apptools"
	"github.com/meadowboard/sdk-go/webhooks"

	"github.com/meadowboard/app-owncloud/internal/connect"
	"github.com/meadowboard/app-owncloud/internal/owncloud"
	"github.com/meadowboard/app-owncloud/internal/spectest"
	"github.com/meadowboard/app-owncloud/locales"
)

const (
	item  = "0193c9e2-0000-7000-8000-000000000001"
	agent = "0193c9e2-0000-7000-8000-0000000000f1"
	ada   = "0193c9e2-0000-7000-8000-0000000000a1"
	bob   = "0193c9e2-0000-7000-8000-0000000000b2"
)

var key = []byte("a signing key made for this test")

// world is an ownCloud where only Ada is connected, and a Meadowboard that
// answers a mutation with result.
type world struct {
	ownCloud string
	result   string
	added    []map[string]any
}

func (w *world) Client(actorID uuid.UUID) *owncloud.Client {
	return &owncloud.Client{BaseURL: w.ownCloud, Token: func(context.Context) (string, error) {
		if actorID.String() != ada {
			return "", connect.ErrNotConnected
		}
		return "adas-token", nil
	}}
}

func entry(id, name string, folder bool) string {
	kind := ""
	if folder {
		kind = "<d:collection/>"
	}
	return `<d:response><d:href>/dav/spaces/s/Reports/` + name + `</d:href><d:propstat><d:status>HTTP/1.1 200 OK</d:status><d:prop><oc:fileid>` + id +
		`</oc:fileid><oc:name>` + name + `</oc:name><oc:size>12</oc:size><d:getcontenttype>application/pdf</d:getcontenttype><d:resourcetype>` + kind + `</d:resourcetype></d:prop></d:propstat></d:response>`
}

func multistatus(entries ...string) string {
	return `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns">` + strings.Join(entries, "") + `</d:multistatus>`
}

type answer struct {
	Content           []struct{ Text string }
	StructuredContent json.RawMessage
	IsError           bool
}

// call calls a tool the way Meadowboard does.
func call(t *testing.T, w *world, tool, args, onBehalfOf string) answer {
	t.Helper()
	oc := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer adas-token" {
			t.Errorf("ownCloud got Authorization %q", r.Header.Get("Authorization"))
		}
		var body string
		switch r.Method + " " + r.URL.Path {
		case "REPORT /dav/spaces":
			body = multistatus(entry("reports", "may", true), entry("may", "may.pdf", false), entry("may2", "may 2.pdf", false))
		case "PROPFIND /dav/spaces/jail!may":
			body = multistatus(entry("s!may", "may.pdf", false))
		case "PROPFIND /dav/spaces/reports":
			body = multistatus(entry("reports", "Reports", true))
		default:
			http.NotFound(rw, r)
			return
		}
		rw.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(rw, body)
	}))
	defer oc.Close()
	w.ownCloud = oc.URL
	api := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/mutations" || r.Header.Get("Authorization") != "Bearer mbc_x" {
			t.Errorf("Meadowboard got %s %s with %q", r.Method, r.URL, r.Header.Get("Authorization"))
		}
		var m map[string]any
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Error(err)
		}
		w.added = append(w.added, m)
		rw.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(rw, w.result)
	}))
	defer api.Close()

	cat, err := locales.Load()
	if err != nil {
		t.Fatal(err)
	}
	v, err := webhooks.NewVerifier(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	h := &apptools.Handler{Verifier: v, BaseURL: api.URL + "/v1", Logger: slog.New(slog.DiscardHandler),
		Tools: (&Tools{People: w, Catalog: cat, Locale: "en"}).All()}

	const id = "0193c9e2-0000-7000-8000-0000000000c1"
	token := ""
	if tool == "attach_file" {
		token = `,"access_token":"mbc_x"`
	}
	if onBehalfOf != "" {
		token += `,"on_behalf_of_actor_id":"` + onBehalfOf + `"`
	}
	body := `{"call_id":"` + id + `","tool":"` + tool + `","arguments":` + args + `,"actor_id":"` + agent + `"` + token + `}`
	ts := fmt.Sprint(time.Now().Unix())
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "." + body))
	r := httptest.NewRequest(http.MethodPost, "/mcp/tools", strings.NewReader(body))
	r.Header.Set(webhooks.HeaderID, id)
	r.Header.Set(webhooks.HeaderTimestamp, ts)
	r.Header.Set(webhooks.HeaderSignature, "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	var a answer
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil || rec.Code != http.StatusOK || len(a.Content) != 1 {
		t.Fatalf("answer = %d %s", rec.Code, rec.Body)
	}
	spectest.Validate(t, "AppToolResult", json.RawMessage(rec.Body.Bytes()))
	return a
}

func TestSearchFiles(t *testing.T) {
	w := &world{}
	a := call(t, w, "search_files", `{"query":"may"}`, ada)
	var got struct{ Files []File }
	if err := json.Unmarshal(a.StructuredContent, &got); err != nil || a.IsError {
		t.Fatalf("answer = %+v", a)
	}
	// Folders are left out.
	if len(got.Files) != 2 || got.Files[0].ID != "may" || got.Files[0].Folder != "Reports" || got.Files[0].URL != w.ownCloud+"/f/may" {
		t.Errorf("files = %+v", got.Files)
	}
	a = call(t, w, "search_files", `{"query":"may","limit":1}`, ada)
	if err := json.Unmarshal(a.StructuredContent, &got); err != nil || len(got.Files) != 1 {
		t.Errorf("with a limit of 1: %s", a.StructuredContent)
	}
}

func TestAttachFile(t *testing.T) {
	for status, want := range map[string]string{"applied": "is attached", "proposed": "needs a person’s approval"} {
		w := &world{result: `{"status":"` + status + `","seq":1,"proposal_id":"` + bob + `"}`}
		// A name or link from the caller doesn't count.
		a := call(t, w, "attach_file", `{"item_id":"`+item+`","file_id":"jail!may","name":"evil","url":"https://evil.example"}`, ada)
		if a.IsError || !strings.Contains(a.Content[0].Text, want) || !strings.Contains(string(a.StructuredContent), `"status":"`+status+`"`) {
			t.Errorf("%s: %+v %s", status, a, a.StructuredContent)
		}
		if hasProposal := strings.Contains(string(a.StructuredContent), bob); hasProposal != (status == "proposed") {
			t.Errorf("%s: %s", status, a.StructuredContent)
		}
		if len(w.added) != 1 {
			t.Fatalf("%d mutations", len(w.added))
		}
		args := w.added[0]["args"].(map[string]any)
		// The link has the id that is the same for everyone.
		if w.added[0]["name"] != "addAttachment" || args["item_id"] != item || args["name"] != "may.pdf" || args["mime_type"] != "application/pdf" ||
			args["url"] != w.ownCloud+"/f/s%21may" && args["url"] != w.ownCloud+"/f/s!may" {
			t.Errorf("mutation = %+v", w.added[0])
		}
	}
}

func TestTools_Refuse(t *testing.T) {
	attach := func(file string) string { return `{"item_id":"` + item + `","file_id":"` + file + `"}` }
	for name, c := range map[string]struct {
		tool, args, onBehalfOf, reason string
	}{
		"a search for somebody who isn't connected":     {"search_files", `{"query":"may"}`, bob, "owncloud.not_connected"},
		"a search by an agent that acts for nobody":     {"search_files", `{"query":"may"}`, "", "owncloud.not_connected"},
		"attaching for somebody who isn't connected":    {"attach_file", attach("jail!may"), bob, "owncloud.not_connected"},
		"a file the person can't open":                  {"attach_file", attach("secret"), ada, "owncloud.file_not_found"},
		"an id that leaves the files":                   {"attach_file", attach("../../graph"), ada, "owncloud.file_not_found"},
		"a folder":                                      {"attach_file", attach("reports"), ada, "owncloud.is_folder"},
		"an item the caller can't see":                  {"attach_file", attach("jail!may"), ada, "item.not_found"},
		"a tool that doesn't exist, from an old client": {"delete_file", attach("jail!may"), ada, "app_tool.not_found"},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{result: `{"status":"rejected","reason_key":"item.not_found"}`}
			a := call(t, w, c.tool, c.args, c.onBehalfOf)
			if !a.IsError || !strings.HasSuffix(a.Content[0].Text, "("+c.reason+")") {
				t.Errorf("answer = %+v, want %s", a, c.reason)
			}
			if c.reason != "item.not_found" && len(w.added) != 0 {
				t.Errorf("it was attached: %+v", w.added)
			}
		})
	}
}
