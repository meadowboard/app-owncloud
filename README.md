<p align="center">
  <a href="https://meadowboard.com">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/meadowboard/.github/main/profile/meadowboard-logo-dark.svg">
      <img src="https://raw.githubusercontent.com/meadowboard/.github/main/profile/meadowboard-logo-light.svg" alt="Meadowboard" width="300">
    </picture>
  </a>
</p>

<p align="center">
  <strong>ownCloud files on Meadowboard items.</strong> Pick a file from ownCloud Infinite Scale (oCIS),<br>
  or let an agent find it. The file stays where it is; the item gets a link.
</p>

<p align="center">
  <a href="#readme"><img src="https://img.shields.io/badge/status-pre--release-c2410c" alt="Status: pre-release"></a>
  <a href="https://github.com/meadowboard/app-owncloud/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/meadowboard/app-owncloud/ci.yml?branch=main&label=CI" alt="CI"></a>
  <a href="https://github.com/meadowboard/app-owncloud/pkgs/container/app-owncloud"><img src="https://img.shields.io/badge/image-ghcr.io%2Fmeadowboard%2Fapp-owncloud-2496ed" alt="Container image"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="License: Apache-2.0"></a>
</p>

<p align="center">
  <a href="https://meadowboard.com">Website</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="docs/running.md">Settings</a> ·
  <a href="#contributing">Contributing</a> ·
  <a href="SECURITY.md">Security</a>
</p>

> [!WARNING]
> **Meadowboard isn't stable yet.** There is no supported release, and the API, the data model and everything built on them can still change in breaking ways from one commit to the next. Please don't trust it with work you can't afford to lose. Trying it out and telling us what breaks is very welcome.

## What's in here

Meadowboard is an open-source project tracker built for teams where coding agents do much of the work. Agents and apps go through one public API and an MCP server, and people supervise in a local-first web client. This app connects it with [ownCloud Infinite Scale](https://github.com/owncloud/ocis) (oCIS).

- **Pick a file on an item.** People connect their own ownCloud account, browse their spaces and shares or search by name, and pick a file. The item gets the file's name and link.
- **Tools for agents.** Agents connected to Meadowboard over MCP can find files and attach one to an item, with the account of the person they act for. Their attachments go through the same review rules as their other changes.
- **Links only.** The app never downloads, copies or shares a file. Who can open it stays ownCloud's decision.
- **Everyone sees their own files.** There is no shared or admin account. Access to ownCloud is stored encrypted and never reaches the browser or Meadowboard.

ownCloud Classic (version 10) has a different API and isn't supported.

It is an ordinary Meadowboard app with no privileges beyond the scope an admin grants at install time, which is adding attachments. [docs/how-it-works.md](docs/how-it-works.md) covers the sign-in, what is stored and what agents can do.

## Quick start

You need a Meadowboard workspace, ownCloud Infinite Scale, PostgreSQL 16 or newer, and a public `https` address for the app.

```sh
docker run -p 8080:8080 -e MEADOWBOARD_OWNCLOUD_BASE_URL=https://owncloud-app.example.com \
  ghcr.io/meadowboard/app-owncloud:main
```

1. With only the base URL set, the app serves its manifest at `<base URL>/manifest.json`. An owner or admin installs it from there in Meadowboard, which shows the app's credentials once.
2. Register the app as a client of ownCloud's sign-in, with the redirect address `<base URL>/connect/owncloud`.
3. Restart the app with the credentials, `DATABASE_URL`, `OWNCLOUD_URL` and the other settings.

[docs/running.md](docs/running.md) lists every setting and shows how to register the client.

## Development

You need Go 1.27 or newer, Docker for the database and end-to-end tests, and Node.js 22 or newer for the file picker's tests.

```sh
make specs             # fetch the specs pinned in SPECS_VERSION into .specs/
go test -short ./...   # unit and contract tests
go test ./...          # and the store's tests against PostgreSQL
make uitest            # the file picker in a browser: keyboard, axe-core, pseudo-locale
./scripts/e2e.sh       # end-to-end tests against real servers
golangci-lint run
```

The end-to-end tests build the Meadowboard server pinned in `e2e/SERVER_VERSION`, start ownCloud Infinite Scale in Docker with its demo users, and install the app from its manifest. They sign two people in, attach files as people and as an agent, and check that nobody reaches files or items they can't see. Set `MB_TEST_PG_IMAGE` (for example `postgres:16`) to test the store against another PostgreSQL version.

## Contributing

You don't need anyone's permission to start. Some good ways in:

- **Report something.** A bug, a file the app can't find, a step missing from this README: [open an issue](https://github.com/meadowboard/app-owncloud/issues/new). Security problems go through [SECURITY.md](SECURITY.md) instead, never a public issue.
- **Fix something.** Small pull requests get reviewed fastest. For anything bigger, open an issue first so we can agree on the approach.

Before your first pull request, read [CONTRIBUTING.md](CONTRIBUTING.md). Two things matter from the start: every commit is signed off under the [DCO](https://developercertificate.org/) (`git commit -s`) and [signed](CONTRIBUTING.md#signed-commits) with a GPG or SSH key so GitHub shows it as Verified, and [AGENTS.md](AGENTS.md) holds the architecture rules, which apply to people and coding agents alike. Everyone taking part follows the [code of conduct](https://github.com/meadowboard/.github/blob/main/CODE_OF_CONDUCT.md).

## License

[Apache License 2.0](LICENSE). Every feature is open source; nothing is held back for a paid edition.

---

<sub>Meadowboard lives in several repositories: <a href="https://github.com/meadowboard/server">server</a> · <a href="https://github.com/meadowboard/web">web</a> · <a href="https://github.com/meadowboard/sdk-go">sdk-go</a> · <a href="https://github.com/meadowboard/sdk-js">sdk-js</a> · <a href="https://github.com/meadowboard/app-github">app-github</a> · <a href="https://github.com/meadowboard/app-forgejo">app-forgejo</a> · <a href="https://github.com/meadowboard/app-triage">app-triage</a> · <b>app-owncloud</b></sub>
