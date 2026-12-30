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
  <a href="#contributing">Contributing</a> ·
  <a href="SECURITY.md">Security</a>
</p>

> [!WARNING]
> **Meadowboard isn't stable yet.** There is no supported release, and the API, the data model and everything built on them can still change in breaking ways from one commit to the next. Please don't trust it with work you can't afford to lose. Trying it out and telling us what breaks is very welcome.

## Status

This repository is being set up. The app serves its manifest, so far without anything to click. The file picker and the tools for agents come next.

It is for **ownCloud Infinite Scale** (oCIS). ownCloud Classic (version 10) has a different API and isn't supported.

## Development

You need Go 1.27 or newer.

```sh
make specs   # fetch the specs pinned in SPECS_VERSION into .specs/
make test    # unit and contract tests
make lint    # golangci-lint
```

## Contributing

Before your first pull request, read [CONTRIBUTING.md](CONTRIBUTING.md) and [AGENTS.md](AGENTS.md), which holds the architecture rules for people and coding agents alike. Everyone taking part follows the [code of conduct](https://github.com/meadowboard/.github/blob/main/CODE_OF_CONDUCT.md). Security problems go through [SECURITY.md](SECURITY.md), never a public issue.

## License

[Apache License 2.0](LICENSE). Every feature is open source; nothing is held back for a paid edition.

---

<sub>Meadowboard lives in several repositories: <a href="https://github.com/meadowboard/server">server</a> · <a href="https://github.com/meadowboard/web">web</a> · <a href="https://github.com/meadowboard/sdk-go">sdk-go</a> · <a href="https://github.com/meadowboard/sdk-js">sdk-js</a> · <a href="https://github.com/meadowboard/app-github">app-github</a> · <a href="https://github.com/meadowboard/app-forgejo">app-forgejo</a> · <a href="https://github.com/meadowboard/app-triage">app-triage</a> · <b>app-owncloud</b></sub>
