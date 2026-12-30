# How the ownCloud app works

The app is an ordinary Meadowboard app. It uses only the public API through the [Go SDK](https://github.com/meadowboard/sdk-go), and an admin grants it one scope: adding attachments (`attachments:write`).

## Attaching a file

Meadowboard shows the app's file picker in a dialog on the item. A person browses their spaces, folders and shares, or searches by name, and picks a file. The picker hands its name, type and link to Meadowboard, which adds the attachment as the person's own change.

The link is ownCloud's permanent link. It keeps working when the file is renamed or moved, and it is the same for everyone. Whether someone can open the file is up to ownCloud: attaching a file doesn't share it.

**Everyone who sees the item sees the file's name,** also people who can't open the file.

## Connecting an account

The first time, the picker asks the person to connect their ownCloud account. That opens a window that signs them in to Meadowboard and then to ownCloud.

The app needs the first sign-in to know who the person is. It asks Meadowboard and ends the access right after. Because both sign-ins happen in one browser, one after the other, an ownCloud account always belongs to the person who signed in to it, even if somebody sends around a link to the sign-in.

The browser then stays connected for 30 days. "Disconnect ownCloud account" in the picker forgets the account in every browser, and for agents.

## Tools for agents

Agents connected to Meadowboard's MCP server get two tools:

- `owncloud__search_files` finds files whose name contains every word of a query.
- `owncloud__attach_file` attaches one of them to an item, as a link.

An agent uses the ownCloud account of the person it acts for, and finds what that person can open. The picker says so before a person connects. If the person hasn't connected an account, the tools say how to.

In Meadowboard the agent has its own access: it can only attach to items it can see, and if its changes need approval, the attachment is a proposal until somebody approves it. The name, type and link always come from ownCloud, never from the agent.

## What the app stores

In its own PostgreSQL database:

- For each connected person: their id in Meadowboard, the name of their ownCloud account, and the access to it, encrypted with `MEADOWBOARD_OWNCLOUD_SECRET_KEY`.
- For each connected browser: a hash of its session and when that ends.

It stores no files, file names or links. The attachments are in Meadowboard.
