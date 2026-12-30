# Running the ownCloud app

The app needs PostgreSQL 16 or newer, ownCloud Infinite Scale and a public `https` address. People's browsers open the app, so they have to reach that address too.

## Install

1. Start it with only `MEADOWBOARD_OWNCLOUD_BASE_URL` set. It serves its manifest at `<base URL>/manifest.json`.
2. In Meadowboard, an owner or admin installs the app from that URL. Meadowboard shows the app's OAuth client id and secret and its signing secret once.
3. [Register the app with ownCloud's sign-in](#the-client-at-ownclouds-sign-in).
4. Restart the app with all the settings below.

After that, items have a button that adds a file from ownCloud. Each person connects their own account the first time they use it.

## Settings

| Variable | |
|---|---|
| `MEADOWBOARD_OWNCLOUD_BASE_URL` | The app's `https` URL. Required. |
| `MEADOWBOARD_OWNCLOUD_ADDR` | The address to listen on. Default `:8080`. |
| `MEADOWBOARD_OWNCLOUD_SECRET_KEY` | 32 random bytes in base64, such as from `openssl rand -base64 32`. Encrypts people's access to ownCloud in the database. With another key, everyone has to connect again. |
| `MEADOWBOARD_URL` | The workspace's URL, such as `https://acme.meadowboard.com`. Only this site can show the file picker. |
| `MEADOWBOARD_CLIENT_ID`, `MEADOWBOARD_CLIENT_SECRET` | The app's OAuth client, from the install. Setting the id turns on everything besides the manifest. |
| `MEADOWBOARD_SIGNING_SECRET` | The app's signing secret (`whsec_…`), from the install. Meadowboard signs its calls of the tools for agents with it. |
| `DATABASE_URL` | The app's PostgreSQL database, such as `postgres://app@db/meadowboard_owncloud`. The app creates its tables. |
| `OWNCLOUD_URL` | ownCloud's `https` URL, as people open it. |
| `OWNCLOUD_CLIENT_ID`, `OWNCLOUD_CLIENT_SECRET` | The app's client at ownCloud's sign-in. Leave the secret out for a public client. |
| `OWNCLOUD_OIDC_ISSUER` | The OpenID Connect provider that ownCloud uses, if it isn't the built-in one. Default: `OWNCLOUD_URL`. |

## The client at ownCloud's sign-in

ownCloud signs people in with OpenID Connect. The app is a client there, with these properties:

- Redirect address: `<base URL>/connect/owncloud`
- Grants: authorization code with PKCE, and refresh tokens
- Scopes: `openid profile email offline_access`

**With the provider built into ownCloud,** list the client in `idp.yaml` in ownCloud's configuration directory (`/etc/ocis` in the container) and restart ownCloud:

```yaml
clients:
  - id: web
    name: ownCloud Web app
    trusted: true
    redirect_uris:
      - https://cloud.example.com/
      - https://cloud.example.com/oidc-callback.html
      - https://cloud.example.com/oidc-silent-redirect.html
    origins:
      - https://cloud.example.com
  - id: meadowboard
    name: Meadowboard
    secret: <a long random secret>
    application_type: web
    redirect_uris:
      - https://owncloud-app.example.com/connect/owncloud
```

A list in this file replaces ownCloud's own one. Keep the `web` client in it, or nobody can sign in to ownCloud in the browser, and the clients of the desktop and mobile apps if people use them.

**With another provider,** such as Keycloak, register the client there and set `OWNCLOUD_OIDC_ISSUER` to the same issuer that ownCloud uses. ownCloud has to accept the access tokens that the provider gives the app.

## As a container

Every commit on `main` is published as `ghcr.io/meadowboard/app-owncloud:main` (and `:sha-<commit>` to pin one build). To build the image yourself:

```sh
docker build --build-arg VERSION=1.0.0 -t meadowboard-owncloud .
docker run -p 8080:8080 -e MEADOWBOARD_OWNCLOUD_BASE_URL=https://owncloud-app.example.com meadowboard-owncloud
```

The image runs the app as an unprivileged user on port 8080. Put a TLS-terminating proxy in front of it for the `https` address. If the app and Meadowboard run on the same private network, list the app's host name in the server's `MB_TRUSTED_APP_HOSTS`.
