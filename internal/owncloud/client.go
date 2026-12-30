// Package owncloud reads files from ownCloud Infinite Scale as one person:
// their spaces with the Graph API, and folders, files and search with
// WebDAV. It only ever reads what files are called and where they are,
// never their content.
package owncloud

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// maxBody bounds an answer from ownCloud.
	maxBody = 16 << 20
	// MaxEntries is the most entries a folder listing returns.
	MaxEntries = 1000
	// MaxResults is the most files a search returns.
	MaxResults = 50
	// maxTerms bounds the words of a search.
	maxTerms = 10
)

var (
	// ErrNotFound means that the file or folder doesn't exist, or that the
	// person may not see it.
	ErrNotFound = errors.New("owncloud: not found")
	// ErrUnauthorized means that ownCloud doesn't accept the access token.
	ErrUnauthorized = errors.New("owncloud: the access token isn't valid")
)

// Client reads from one ownCloud as the person that Token signs in.
type Client struct {
	// BaseURL is the ownCloud's URL, without a trailing slash.
	BaseURL string
	// HTTP defaults to http.DefaultClient.
	HTTP *http.Client
	// Token returns an access token of the person.
	Token     func(ctx context.Context) (string, error)
	UserAgent string
}

// SpaceKind says what a space is.
type SpaceKind string

// The kinds of spaces. Shared holds what others shared with the person.
const (
	Personal SpaceKind = "personal"
	Shared   SpaceKind = "shared"
	Project  SpaceKind = "project"
)

// Space is a place that holds files.
type Space struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	Kind SpaceKind `json:"kind"`
}

// File is a file or a folder.
type File struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Folder bool   `json:"folder"`
	// MimeType is empty for folders.
	MimeType string `json:"mime_type,omitempty"`
	Size     int64  `json:"size"`
	// Modified is nil when ownCloud doesn't say.
	Modified *time.Time `json:"modified,omitempty"`
	// Path is the folder a search result is in, relative to its space.
	Path string `json:"path,omitempty"`
}

// Me returns the name of the person's account.
func (c *Client) Me(ctx context.Context) (string, error) {
	var me struct {
		DisplayName string `json:"displayName"`
		AccountName string `json:"onPremisesSamAccountName"`
	}
	if err := c.graph(ctx, "/graph/v1.0/me", &me); err != nil {
		return "", err
	}
	if me.DisplayName == "" {
		return me.AccountName, nil
	}
	return me.DisplayName, nil
}

// Spaces returns the person's own space, what is shared with them and the
// project spaces they are a member of, in this order.
func (c *Client) Spaces(ctx context.Context) ([]Space, error) {
	var drives struct {
		Value []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			DriveType string `json:"driveType"`
			Root      struct {
				Deleted *struct{} `json:"deleted"`
			} `json:"root"`
		} `json:"value"`
	}
	if err := c.graph(ctx, "/graph/v1.0/me/drives", &drives); err != nil {
		return nil, err
	}
	kinds := map[string]SpaceKind{"personal": Personal, "virtual": Shared, "project": Project}
	order := map[SpaceKind]int{Personal: 0, Shared: 1, Project: 2}
	spaces := []Space{}
	for _, d := range drives.Value {
		// Mount points are inside the space of shares, and a disabled
		// space is marked as deleted.
		kind, ok := kinds[d.DriveType]
		if !ok || d.Root.Deleted != nil || !validID(d.ID) {
			continue
		}
		spaces = append(spaces, Space{ID: d.ID, Name: d.Name, Kind: kind})
	}
	slices.SortStableFunc(spaces, func(a, b Space) int {
		if a.Kind != b.Kind {
			return order[a.Kind] - order[b.Kind]
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return spaces, nil
}

func (c *Client) graph(ctx context.Context, path string, out any) error {
	body, err := c.do(ctx, http.MethodGet, path, nil, nil, http.StatusOK)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("owncloud: GET %s: %w", path, err)
	}
	return nil
}

const props = `<d:prop xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns"><oc:fileid/><oc:name/><oc:size/><oc:shareroot/>` +
	`<d:getcontenttype/><d:resourcetype/><d:getlastmodified/></d:prop>`

// List returns what is in a folder, folders first and then by name, and
// whether there is more than it returns. A space's id is its top folder's.
func (c *Client) List(ctx context.Context, folderID string) (files []File, more bool, err error) {
	entries, err := c.propfind(ctx, folderID, "1")
	if err != nil {
		return nil, false, err
	}
	// The first entry is the folder itself.
	if len(entries) == 0 || !entries[0].Folder {
		return nil, false, ErrNotFound
	}
	files = entries[1:]
	slices.SortStableFunc(files, func(a, b File) int {
		if a.Folder != b.Folder {
			if a.Folder {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	if len(files) > MaxEntries {
		return files[:MaxEntries], true, nil
	}
	return files, false, nil
}

// File returns one file or folder. Its id can differ from the one asked
// for: a file shared with the person has one id where it is shared and one
// that is the same for everyone, and this returns the latter.
func (c *Client) File(ctx context.Context, id string) (*File, error) {
	entries, err := c.propfind(ctx, id, "0")
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, ErrNotFound
	}
	return &entries[0], nil
}

func (c *Client) propfind(ctx context.Context, id, depth string) ([]File, error) {
	if !validID(id) {
		return nil, ErrNotFound
	}
	body := []byte(`<?xml version="1.0"?><d:propfind xmlns:d="DAV:">` + props + `</d:propfind>`)
	h := http.Header{"Depth": {depth}, "Content-Type": {"application/xml"}}
	out, err := c.do(ctx, "PROPFIND", "/dav/spaces/"+url.PathEscape(id), h, body, http.StatusMultiStatus)
	if err != nil {
		return nil, err
	}
	return parse(out)
}

// Search returns files and folders whose name contains every word of query,
// best match first.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]File, error) {
	pattern := searchPattern(query)
	if pattern == "" {
		return []File{}, nil
	}
	if limit <= 0 || limit > MaxResults {
		limit = MaxResults
	}
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0"?><oc:search-files xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns">` + props + `<oc:search><oc:pattern>`)
	if err := xml.EscapeText(&b, []byte(pattern)); err != nil {
		return nil, err
	}
	fmt.Fprintf(&b, `</oc:pattern><oc:limit>%d</oc:limit></oc:search></oc:search-files>`, limit)
	out, err := c.do(ctx, "REPORT", "/dav/spaces", http.Header{"Content-Type": {"application/xml"}}, b.Bytes(), http.StatusMultiStatus)
	if err != nil {
		return nil, err
	}
	files, err := parse(out)
	return files[:min(len(files), limit)], err
}

// searchPattern turns words into ownCloud's query language, which has
// quoted values with * as a wildcard and no way to escape a quote.
func searchPattern(query string) string {
	var terms []string
	for _, word := range strings.Fields(query) {
		word = strings.Map(func(r rune) rune {
			if r == '"' || r == '*' || r == '\\' || r < ' ' || r == 0x7f {
				return -1
			}
			return r
		}, word)
		if word != "" && len(terms) < maxTerms {
			terms = append(terms, `name:"*`+word+`*"`)
		}
	}
	return strings.Join(terms, " AND ")
}

// Link returns the address of a file or folder for people. Opening it needs
// access to the file.
func (c *Client) Link(id string) string {
	return c.BaseURL + "/f/" + url.PathEscape(id)
}

// idPattern covers ownCloud's ids, which look like
// "storage$space!node". Dots alone would climb up a path.
var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9$!:._=-]{0,511}$`)

func validID(id string) bool { return idPattern.MatchString(id) }

type multistatus struct {
	Responses []struct {
		Href      string `xml:"DAV: href"`
		Propstats []struct {
			Status string `xml:"DAV: status"`
			Prop   struct {
				FileID       string `xml:"http://owncloud.org/ns fileid"`
				Name         string `xml:"http://owncloud.org/ns name"`
				Size         string `xml:"http://owncloud.org/ns size"`
				ShareRoot    string `xml:"http://owncloud.org/ns shareroot"`
				ContentType  string `xml:"DAV: getcontenttype"`
				LastModified string `xml:"DAV: getlastmodified"`
				ResourceType struct {
					Collection *struct{} `xml:"DAV: collection"`
				} `xml:"DAV: resourcetype"`
			} `xml:"DAV: prop"`
		} `xml:"DAV: propstat"`
	} `xml:"DAV: response"`
}

func parse(body []byte) ([]File, error) {
	var ms multistatus
	if err := xml.Unmarshal(body, &ms); err != nil {
		return nil, fmt.Errorf("owncloud: read a multistatus answer: %w", err)
	}
	files := []File{}
	for _, r := range ms.Responses {
		for _, ps := range r.Propstats {
			if fields := strings.Fields(ps.Status); len(fields) < 2 || fields[1] != "200" {
				continue
			}
			p := ps.Prop
			f := File{ID: p.FileID, Name: p.Name, Folder: p.ResourceType.Collection != nil, Path: folderOf(r.Href, p.ShareRoot)}
			if !validID(f.ID) {
				continue
			}
			f.Size, _ = strconv.ParseInt(p.Size, 10, 64)
			if t, err := http.ParseTime(p.LastModified); err == nil {
				t = t.UTC()
				f.Modified = &t
			}
			if !f.Folder {
				f.MimeType = mimeType(p.ContentType)
			}
			files = append(files, f)
		}
	}
	return files, nil
}

// folderOf returns the folder that a file at a WebDAV path is in, relative
// to its space: "Reports/2026" for /dav/spaces/<id>/Reports/2026/may.pdf.
// What is inside a share is relative to the share, so its name goes first.
func folderOf(href, shareRoot string) string {
	p, err := url.PathUnescape(href)
	if err != nil {
		return ""
	}
	rest, ok := strings.CutPrefix(p, "/dav/spaces/")
	if !ok {
		return ""
	}
	_, rest, _ = strings.Cut(rest, "/")
	dir := path.Dir("/" + strings.Trim(rest, "/"))
	if rest == "" {
		dir = "/"
	}
	return strings.Trim(path.Join("/", shareRoot, dir), "/")
}

// mimeType returns the type without parameters, or the one for unknown
// files.
func mimeType(v string) string {
	if t, _, err := mime.ParseMediaType(v); err == nil && len(t) <= 255 {
		return t
	}
	return "application/octet-stream"
}

func (c *Client) do(ctx context.Context, method, path string, h http.Header, body []byte, want int) ([]byte, error) {
	token, err := c.Token(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range h {
		req.Header[k] = v
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("owncloud: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusForbidden:
		return nil, ErrNotFound
	case resp.StatusCode != want:
		return nil, fmt.Errorf("owncloud: %s answered %s", method, resp.Status)
	}
	out, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("owncloud: %w", err)
	}
	if len(out) > maxBody {
		return nil, fmt.Errorf("owncloud: the answer to %s is larger than %d bytes", method, maxBody)
	}
	return out, nil
}
