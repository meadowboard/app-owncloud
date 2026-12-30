package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// scopes are the scopes the admin grants: everything the manifest asks for.
var scopes = []string{"attachments:write"}

// App is the running app.
type App struct {
	URL  string
	http *http.Client
}

func TestOwnCloud(t *testing.T) {
	appDB := os.Getenv("MEADOWBOARD_E2E_APP_URL")
	if appDB == "" {
		t.Skip("set MEADOWBOARD_E2E_APP_URL to an empty database for the app, or run scripts/e2e.sh")
	}
	stack := Start(t)
	ada := stack.Owner
	bob := stack.Invite(t, "bob@example.com")
	bin := buildApp(t)
	listen := "127.0.0.1:" + freePort(t)
	app := &App{URL: stack.Expose(t, "http://"+listen), http: stack.HTTPClient()}
	oc := stack.StartOCIS(t, app.URL+"/connect/owncloud")

	// Install the app the way an admin does: start it without credentials,
	// install it from its manifest, then restart it with what the install
	// returned and the ownCloud settings.
	env := []string{"MEADOWBOARD_OWNCLOUD_ADDR=" + listen, "MEADOWBOARD_OWNCLOUD_BASE_URL=" + app.URL}
	stop := runApp(t, bin, env)
	app.wait(t)
	inst := stack.Install(t, app.URL+"/manifest.json", scopes)
	stop()
	runApp(t, bin, append(env,
		"SSL_CERT_FILE="+filepath.Join(stack.dir, "ca.pem"),
		"MEADOWBOARD_URL="+stack.URL,
		"MEADOWBOARD_CLIENT_ID="+inst.OAuthClient.ClientID,
		"MEADOWBOARD_CLIENT_SECRET="+inst.OAuthClient.ClientSecret,
		"MEADOWBOARD_SIGNING_SECRET="+inst.WebhookSecret.Secret,
		"MEADOWBOARD_OWNCLOUD_SECRET_KEY=MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=",
		"DATABASE_URL="+appDB,
		"OWNCLOUD_URL="+oc.URL,
		"OWNCLOUD_CLIENT_ID="+clientID,
		"OWNCLOUD_CLIENT_SECRET="+clientSecret,
	))
	app.wait(t)

	// Einstein has a folder that he shares with Marie, and a file that he
	// doesn't.
	home := oc.home(t, einstein)
	dav := "/dav/spaces/" + url.PathEscape(home)
	oc.do(t, einstein, "MKCOL", dav+"/Reports", nil, "", http.StatusCreated)
	oc.do(t, einstein, http.MethodPut, dav+"/Reports/Invoice%20May.pdf", http.Header{"Content-Type": {"application/pdf"}}, "%PDF-1.4", http.StatusCreated)
	oc.do(t, einstein, http.MethodPut, dav+"/Diary.md", http.Header{"Content-Type": {"text/markdown"}}, "Dear diary", http.StatusCreated)

	project := newUUID()
	ada.Mutate(t, "createProject", map[string]any{"project_id": project, "key": "WEB", "name": "Web"})
	item := newUUID()
	ada.Mutate(t, "createItem", map[string]any{"item_id": item, "project_id": project, "title": "Pay the invoice"})

	// Nobody is connected yet, and the app says so to agents too.
	agent := stack.Agent(t, "Bookkeeper", []string{"items:read", "items:propose", "attachments:write"})
	if res := callTool(t, agent, "search_files", map[string]any{"query": "invoice"}); !res.IsError || !strings.Contains(string(res.Content), "owncloud.not_connected") {
		t.Fatalf("a search before anyone is connected: %+v", res)
	}

	adasBrowser := stack.Browser(t, ada)
	adas := connect(t, app, oc, adasBrowser, einstein)
	bobs := connect(t, app, oc, stack.Browser(t, bob), marie)

	// The browser is known now, so connecting again takes one step.
	if at, page := adasBrowser.get(t, app.URL+"/connect?actor="+actorID(t, ada)); at != nil || sessionToken(page) == "" {
		t.Errorf("connecting again leads to %v", at)
	}

	// Ada browses to the invoice.
	var me struct {
		ActorID string `json:"actor_id"`
		Account string `json:"account"`
	}
	app.get(t, adas, "session", &me, http.StatusOK)
	if me.ActorID != actorID(t, ada) || !strings.Contains(me.Account, "Einstein") {
		t.Errorf("Ada's session = %+v", me)
	}
	var spaces struct {
		Spaces []struct{ ID, Kind string }
	}
	app.get(t, adas, "spaces", &spaces, http.StatusOK)
	if len(spaces.Spaces) == 0 || spaces.Spaces[0].Kind != "personal" {
		t.Fatalf("spaces = %+v", spaces)
	}
	reports := app.find(t, adas, "files?folder="+url.QueryEscape(spaces.Spaces[0].ID), "Reports")
	invoice := app.find(t, adas, "files?folder="+url.QueryEscape(reports), "Invoice May.pdf")
	diary := app.find(t, adas, "files?folder="+url.QueryEscape(spaces.Spaces[0].ID), "Diary.md")
	var pick struct {
		URL      string `json:"url"`
		Name     string `json:"name"`
		MimeType string `json:"mime_type"`
	}
	app.get(t, adas, "files/"+url.PathEscape(invoice), &pick, http.StatusOK)
	if pick.Name != "Invoice May.pdf" || pick.MimeType != "application/pdf" || !strings.HasPrefix(pick.URL, oc.URL+"/f/") {
		t.Errorf("picked %+v", pick)
	}

	// Bob sees none of it until it is shared with him, and then links to
	// the same address.
	app.get(t, bobs, "files/"+url.PathEscape(invoice), nil, http.StatusNotFound)
	app.get(t, bobs, "files?folder="+url.QueryEscape(reports), nil, http.StatusNotFound)
	oc.share(t, home, reports)
	oc.waitForIndex(t, einstein, "Invoice May.pdf")
	var shared struct {
		URL string `json:"url"`
	}
	waitFor(t, 30*time.Second, "the shared invoice in Bob's search", func() bool {
		id := app.look(t, bobs, "search?q=invoice+may", "Invoice May.pdf")
		if id == "" {
			return false
		}
		app.get(t, bobs, "files/"+url.PathEscape(id), &shared, http.StatusOK)
		return true
	})
	if shared.URL != pick.URL {
		t.Errorf("Bob links to %s, Ada to %s", shared.URL, pick.URL)
	}
	app.get(t, bobs, "files/"+url.PathEscape(diary), nil, http.StatusNotFound)
	if id := app.look(t, bobs, "search?q=diary", "Diary.md"); id != "" {
		t.Error("Bob finds Ada's diary")
	}

	// Ada's agent finds the invoice with her account and proposes to
	// attach it. Bob approves, and the item has the link.
	var found struct {
		Files []struct{ ID, Name, Folder, URL string }
	}
	waitFor(t, 30*time.Second, "the invoice in the agent's search", func() bool {
		res := callTool(t, agent, "search_files", map[string]any{"query": "may invoice"})
		if res.IsError {
			t.Fatalf("search_files: %s", res.Content)
		}
		if err := json.Unmarshal(res.Structured, &found); err != nil {
			t.Fatal(err)
		}
		return len(found.Files) == 1
	})
	if f := found.Files[0]; f.Name != "Invoice May.pdf" || f.Folder != "Reports" || f.URL != pick.URL {
		t.Errorf("the agent found %+v", f)
	}
	res := callTool(t, agent, "attach_file", map[string]any{"item_id": item, "file_id": found.Files[0].ID})
	var attached struct {
		Status     string
		ProposalID string `json:"proposal_id"`
	}
	if err := json.Unmarshal(res.Structured, &attached); err != nil || res.IsError || attached.Status != "proposed" {
		t.Fatalf("attach_file: %+v %s", attached, res.Content)
	}
	if got := attachments(t, ada, item); len(got) != 0 {
		t.Errorf("attached before it was approved: %+v", got)
	}
	bob.Mutate(t, "approveProposal", map[string]any{"proposal_id": attached.ProposalID})
	if got := attachments(t, ada, item); len(got) != 1 || got[0].Name != "Invoice May.pdf" || got[0].URL != pick.URL || got[0].MimeType != "application/pdf" {
		t.Errorf("attachments = %+v", got)
	}

	// A person's own call is applied right away, from their own files only.
	if res := callTool(t, bob, "attach_file", map[string]any{"item_id": item, "file_id": diary}); !res.IsError || !strings.Contains(string(res.Content), "owncloud.file_not_found") {
		t.Errorf("Bob attaches Ada's diary: %s", res.Content)
	}
	if res := callTool(t, ada, "attach_file", map[string]any{"item_id": item, "file_id": diary}); res.IsError {
		t.Errorf("Ada attaches her diary: %s", res.Content)
	}
	if got := attachments(t, ada, item); len(got) != 2 {
		t.Errorf("attachments = %+v", got)
	}

	// Items that the caller can't see are out of reach: the agent isn't in
	// the private project, and needs its own grant for confidential items.
	private := newUUID()
	ada.Mutate(t, "createProject", map[string]any{"project_id": private, "key": "PRV", "name": "Private", "visibility": "private"})
	for name, args := range map[string]map[string]any{
		"private":      {"project_id": private, "title": "Quarterly numbers"},
		"confidential": {"project_id": project, "title": "A security hole", "confidential": true},
	} {
		id := newUUID()
		args["item_id"] = id
		ada.Mutate(t, "createItem", args)
		caller := agent
		if name == "private" {
			caller = bob
		}
		file := invoice
		if caller == bob {
			file = app.look(t, bobs, "search?q=invoice", "Invoice May.pdf")
		}
		res := callTool(t, caller, "attach_file", map[string]any{"item_id": id, "file_id": file})
		if !res.IsError || !strings.Contains(string(res.Content), "item.not_found") || strings.Contains(string(res.Content), args["title"].(string)) {
			t.Errorf("attaching to a %s item: %s", name, res.Content)
		}
		if got := attachments(t, ada, id); len(got) != 0 {
			t.Errorf("the %s item got %+v", name, got)
		}
	}

	// Disconnecting ends the access of the browser and of the agent.
	app.call(t, http.MethodDelete, adas, "connection", nil, http.StatusOK)
	app.get(t, adas, "spaces", nil, http.StatusUnauthorized)
	if res := callTool(t, agent, "search_files", map[string]any{"query": "invoice"}); !res.IsError || !strings.Contains(string(res.Content), "owncloud.not_connected") {
		t.Errorf("a search after disconnecting: %s", res.Content)
	}
	app.get(t, bobs, "spaces", nil, http.StatusOK)
}

// connect connects a person's ownCloud account in their browser, and
// returns the session that the picker gets.
func connect(t *testing.T, app *App, oc *OCIS, b *Browser, u ocisUser) string {
	t.Helper()
	toMeadowboard, _ := b.get(t, app.URL+"/connect?actor="+actorID(t, b.mb))
	if toMeadowboard == nil {
		t.Fatal("/connect doesn't lead to Meadowboard")
	}
	toOwnCloud, page := b.get(t, b.approve(t, toMeadowboard))
	if toOwnCloud == nil {
		t.Fatalf("after Meadowboard the app doesn't lead to ownCloud: %s", page)
	}
	_, page = b.get(t, b.signIn(t, oc, toOwnCloud, u))
	token := sessionToken(page)
	if token == "" {
		t.Fatalf("no session after both sign-ins: %s", page)
	}
	return token
}

var tokenPattern = regexp.MustCompile(`data-token="([A-Z0-9]+)"`)

func sessionToken(page string) string {
	if m := tokenPattern.FindStringSubmatch(page); m != nil {
		return m[1]
	}
	return ""
}

func (a *App) wait(t *testing.T) {
	t.Helper()
	waitFor(t, 15*time.Second, "the app to serve its manifest", func() bool {
		resp, err := a.http.Get(a.URL + "/manifest.json")
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
}

func (a *App) get(t *testing.T, session, path string, out any, want int) {
	t.Helper()
	a.call(t, http.MethodGet, session, path, out, want)
}

func (a *App) call(t *testing.T, method, session, path string, out any, want int) {
	t.Helper()
	req, err := http.NewRequest(method, a.URL+"/ui/api/"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+session)
	resp, err := a.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("%s %s: %s, want %d: %s", method, path, resp.Status, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
	}
}

// look returns the id of a file in a list or a search, or "".
func (a *App) look(t *testing.T, session, path, name string) string {
	t.Helper()
	var res struct {
		Files []struct{ ID, Name string }
	}
	a.get(t, session, path, &res, http.StatusOK)
	for _, f := range res.Files {
		if f.Name == name {
			return f.ID
		}
	}
	return ""
}

func (a *App) find(t *testing.T, session, path, name string) string {
	t.Helper()
	id := a.look(t, session, path, name)
	if id == "" {
		t.Fatalf("%s has no %s", path, name)
	}
	return id
}

type toolResult struct {
	Content    json.RawMessage `json:"content"`
	Structured json.RawMessage `json:"structuredContent"`
	IsError    bool            `json:"isError"`
}

// callTool calls one of the app's tools through Meadowboard.
func callTool(t *testing.T, s *Session, tool string, args map[string]any) toolResult {
	t.Helper()
	var res toolResult
	s.Do(t, http.MethodPost, "/v1/app-tools/owncloud__"+tool, map[string]any{"arguments": args}, &res, http.StatusOK)
	return res
}

func actorID(t *testing.T, s *Session) string {
	t.Helper()
	var me struct {
		Actor struct{ ID string }
	}
	s.Do(t, http.MethodGet, "/v1/me", nil, &me, http.StatusOK)
	return me.Actor.ID
}

type attachment struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	MimeType string `json:"mime_type"`
}

func attachments(t *testing.T, s *Session, item string) []attachment {
	t.Helper()
	var d struct {
		Attachments []attachment `json:"attachments"`
	}
	s.Do(t, http.MethodGet, "/v1/items/"+item, nil, &d, http.StatusOK)
	return d.Attachments
}

func buildApp(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "meadowboard-owncloud")
	cmd := exec.Command("go", "build", "-o", bin, "../cmd/meadowboard-owncloud") //nolint:gosec // a path in the test's temporary directory
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// runApp starts the app and returns a function that stops it. It is also
// stopped when the test ends.
func runApp(t *testing.T, bin string, env []string) func() {
	t.Helper()
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), env...)
	logs := &strings.Builder{}
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	}
	t.Cleanup(func() {
		stop()
		if t.Failed() || os.Getenv("MEADOWBOARD_E2E_LOGS") != "" {
			t.Logf("app log:\n%s", logs.String())
		}
	})
	return stop
}
