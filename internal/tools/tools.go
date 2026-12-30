// Package tools answers the app's MCP tools: agents find files in ownCloud
// and attach one to an item.
//
// An agent finds and attaches what the person it acts for can see, with the
// ownCloud account that person connected in the file picker. The attachment
// itself is added with the call's own access (act_for_caller in the
// manifest), so Meadowboard decides whether the agent may do it.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/meadowboard/sdk-go/apptools"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"

	"github.com/meadowboard/app-owncloud/internal/connect"
	"github.com/meadowboard/app-owncloud/internal/manifest"
	"github.com/meadowboard/app-owncloud/internal/owncloud"
	"github.com/meadowboard/app-owncloud/locales"
)

// defaultResults is how many files a search returns unless it says.
const defaultResults = 20

// People acts for people at ownCloud. *connect.Connector implements it.
type People interface {
	Client(actorID uuid.UUID) *owncloud.Client
}

// Tools are the app's tools.
type Tools struct {
	People  People
	Catalog *locales.Catalog
	// Locale is the language of the answers.
	Locale string
}

// All returns the tools by their name in the manifest.
func (t *Tools) All() map[string]apptools.Tool {
	return map[string]apptools.Tool{
		manifest.ToolSearchFiles: t.searchFiles,
		manifest.ToolAttachFile:  t.attachFile,
	}
}

// File is a file in an answer.
type File struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Folder   string     `json:"folder,omitempty"`
	MimeType string     `json:"mime_type"`
	Size     int64      `json:"size"`
	Modified *time.Time `json:"modified,omitempty"`
	URL      string     `json:"url"`
}

func (t *Tools) searchFiles(ctx context.Context, c *apptools.Call) (*apptools.Result, error) {
	var args struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := c.Decode(&args); err != nil {
		return nil, err
	}
	if args.Limit <= 0 {
		args.Limit = defaultResults
	}
	client := t.People.Client(person(c))
	// Folders are found too, but can't be attached, so ask for all there is.
	found, err := client.Search(ctx, args.Query, owncloud.MaxResults)
	if err != nil {
		return nil, t.explain(err)
	}
	out := struct {
		Files []File `json:"files"`
	}{Files: []File{}}
	for _, f := range found {
		if f.Folder {
			continue
		}
		if len(out.Files) == args.Limit {
			break
		}
		out.Files = append(out.Files, File{ID: f.ID, Name: f.Name, Folder: f.Path, MimeType: f.MimeType, Size: f.Size, Modified: f.Modified, URL: client.Link(f.ID)})
	}
	text, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return &apptools.Result{Text: string(text), Structured: out}, nil
}

func (t *Tools) attachFile(ctx context.Context, c *apptools.Call) (*apptools.Result, error) {
	var args struct {
		ItemID uuid.UUID `json:"item_id"`
		FileID string    `json:"file_id"`
	}
	if err := c.Decode(&args); err != nil {
		return nil, err
	}
	meadowboard, err := c.Client()
	if err != nil {
		return nil, err
	}
	// The name, the type and the link come from ownCloud, never from the
	// caller.
	client := t.People.Client(person(c))
	f, err := client.File(ctx, args.FileID)
	if err != nil {
		return nil, t.explain(err)
	}
	if f.Folder {
		return nil, t.refuse("tools.error.folder", "owncloud.is_folder")
	}
	id, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}
	res, err := mutations.AddAttachment(ctx, meadowboard, gen.AddAttachmentArgs{
		AttachmentId: id, ItemId: args.ItemID, Name: f.Name, MimeType: &f.MimeType, Url: client.Link(f.ID),
	})
	err = mutations.Check(res, err)
	var refused *mutations.ResultError
	if errors.As(err, &refused) && refused.ReasonKey == "item.not_found" {
		return nil, t.refuse("tools.error.item_not_found", "item.not_found")
	}
	if err != nil {
		return nil, err
	}
	out := struct {
		Status       string     `json:"status"`
		ProposalID   *uuid.UUID `json:"proposal_id,omitempty"`
		AttachmentID uuid.UUID  `json:"attachment_id"`
		Name         string     `json:"name"`
		URL          string     `json:"url"`
	}{Status: string(res.Status), AttachmentID: id, Name: f.Name, URL: client.Link(f.ID)}
	key := "tools.attach_file.attached"
	if res.Status == mutations.Proposed {
		key = "tools.attach_file.proposed"
		out.ProposalID = res.ProposalId
	}
	return &apptools.Result{Text: t.Catalog.Format(t.Locale, key, map[string]any{"name": f.Name}), Structured: out}, nil
}

// person is whose files a call is about: the one an agent acts for, or the
// caller.
func person(c *apptools.Call) uuid.UUID {
	if c.OnBehalfOfID != uuid.Nil {
		return c.OnBehalfOfID
	}
	return c.ActorID
}

// explain turns a failure at ownCloud into one the caller can act on.
func (t *Tools) explain(err error) error {
	switch {
	case errors.Is(err, connect.ErrNotConnected), errors.Is(err, owncloud.ErrUnauthorized):
		return t.refuse("tools.error.not_connected", "owncloud.not_connected")
	case errors.Is(err, owncloud.ErrNotFound):
		return t.refuse("tools.error.file_not_found", "owncloud.file_not_found")
	}
	return err
}

func (t *Tools) refuse(key, reason string) error {
	return &apptools.Error{Message: t.Catalog.Format(t.Locale, key, nil), ReasonKey: reason}
}
