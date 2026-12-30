// A workspace that shows the picker in a dialog, an ownCloud with some
// files, and the picker itself, all inside the browser: nothing leaves it.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

const repo = join(import.meta.dirname, '..');
const read = (path) => readFileSync(join(repo, path), 'utf8');

export const WORKSPACE = 'https://acme.test';
const APP = 'https://owncloud-app.test';
export const ADA = '0193c9e2-0000-7000-8000-0000000000a1';
const BOB = '0193c9e2-0000-7000-8000-0000000000b2';

/** Meadowboard's colours (packages/ui/src/tokens in meadowboard/web). */
export const THEMES = {
  light: ['#fbfbf7', '#f3f4ec', '#0d1f17', '#46544c', '#737e77', '#0f3d2a', '#eef6f1', '#17734a', '#136640', '#b3261e'],
  dark: ['#0c130f', '#070c09', '#e8f0ea', '#a6b5ab', '#6d8076', '#74e0a6', '#06140d', '#74e0a6', '#74e0a6', '#ff9d92'],
  'high-contrast-light': ['#ffffff', '#ffffff', '#000000', '#1f2a24', '#000000', '#0d3d26', '#ffffff', '#000000', '#0d3d26', '#8c0009'],
  'high-contrast-dark': ['#000000', '#000000', '#ffffff', '#e3ebe6', '#ffffff', '#b9f0cc', '#000000', '#ffffff', '#b9f0cc', '#ffdad6'],
};
const TOKENS = ['bg', 'surface', 'text', 'text-muted', 'border', 'accent', 'on-accent', 'focus', 'link', 'danger'];
const themeOf = (name) => ({
  name,
  tokens: Object.fromEntries(TOKENS.map((token, i) => [`--mb-color-${token}`, THEMES[name][i]])),
});

/** The host's side of the app bridge, reduced to what a picker sees. */
const host = (options) => `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Add from ownCloud</title></head>
<body style="margin:0">
<iframe title="ownCloud" src="${APP}/ui/picker?mb_locale=en&amp;mb_theme=light"
  sandbox="allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-same-origin"
  referrerpolicy="no-referrer" style="display:block;border:0;inline-size:100%;block-size:100dvh"></iframe>
<script>
window.picks = [];
const frame = document.querySelector('iframe');
window.addEventListener('message', (event) => {
  if (event.source !== frame.contentWindow || event.origin !== '${APP}' || event.data.type !== 'hello') return;
  const { port1, port2 } = new MessageChannel();
  port1.onmessage = ({ data }) => {
    if (data.type === 'ready') { frame.dataset.ready = ''; frame.focus(); }
    if (data.method === 'dialog.close') window.picks.push(data.params.result ?? null);
  };
  window.send = (event, data) => port1.postMessage({ mb: 'app-bridge', v: 1, type: 'event', event, data });
  frame.contentWindow.postMessage(${JSON.stringify({
    mb: 'app-bridge',
    v: 1,
    type: 'connect',
    version: 1,
    app: { id: 'a', manifest_id: 'com.meadowboard.owncloud' },
    scopes: ['attachments:write'],
    locale: options.locale,
    theme: themeOf(options.theme),
    context: { slot: 'attachment_source', workspace_url: WORKSPACE, actor_id: ADA },
  })}, '${APP}', [port2]);
});
</script></body></html>`;

const file = (id, name, extra = {}) => ({
  id,
  name,
  folder: false,
  mime_type: 'application/pdf',
  size: 1000,
  modified: '2026-05-04T10:00:00Z',
  ...extra,
});
const folder = (id, name) => ({ id, name, folder: true, size: 0, modified: '2026-05-04T10:00:00Z' });

const FOLDERS = {
  mine: [folder('reports', 'Reports'), folder('empty', 'Drafts'), file('notes', 'notes.md')],
  reports: [folder('2026', '2026'), file('may', 'may.pdf')],
  2026: [file('june', 'june.pdf')],
  empty: [],
  many: Array.from({ length: 120 }, (_, i) => file(`f${i}`, `scan ${i + 1}.pdf`)),
};
const FILES = Object.values(FOLDERS).flat();

/** Every message in brackets, so that text that isn't a message stands out. */
export function pseudo() {
  const messages = JSON.parse(read('locales/en.json'));
  return JSON.stringify(Object.fromEntries(Object.entries(messages).map(([key, text]) => [key, `[${text} ļőŋģęŕ ţęxţ]`])));
}

/** Opens the picker in a workspace, and returns its frame and what happened. */
export async function openPicker(page, { connected = true, locale = 'en', theme = 'light', signsInAs = ADA } = {}) {
  const state = { sessions: new Map(), failing: false, requests: [], connects: 0 };
  if (connected) state.sessions.set('kept', ADA);
  const context = page.context();
  const json = (route, status, body) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });

  await context.route(`${WORKSPACE}/**`, (route) => route.fulfill({ contentType: 'text/html', body: host({ locale, theme }) }));
  await context.route(`${APP}/**`, (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    if (path === '/ui/picker')
      return route.fulfill({
        contentType: 'text/html',
        headers: { 'Content-Security-Policy': "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'" },
        body: read('internal/web/picker.html').replace('{{.Workspace}}', WORKSPACE),
      });
    if (path.startsWith('/ui/static/')) {
      const contentType = path.endsWith('.css') ? 'text/css' : 'text/javascript';
      return route.fulfill({ contentType, body: read(`internal/web/static/${path.split('/').at(-1)}`) });
    }
    if (path === '/locales/en-XA.json') return route.fulfill({ contentType: 'application/json', body: pseudo() });
    if (path === '/locales/en.json') return route.fulfill({ contentType: 'application/json', body: read('locales/en.json') });
    if (path === '/connect') {
      state.connects += 1;
      state.connectUrl = url;
      state.sessions.set('new', signsInAs === ADA ? ADA : BOB);
      return route.fulfill({
        contentType: 'text/html',
        body: '<!doctype html><title>Connected</title><body data-token="new"><script type="module" src="/connect/connected.js"></script>',
      });
    }
    if (path === '/connect/connected.js') return route.fulfill({ contentType: 'text/javascript', body: read('internal/connect/connected.js') });

    if (!path.startsWith('/ui/api/')) return json(route, 404, {});
    const actor = state.sessions.get(route.request().headers().authorization?.replace('Bearer ', ''));
    state.requests.push(`${route.request().method()} ${path.slice('/ui/api/'.length)}${url.search}`);
    if (!actor) return json(route, 401, { error: 'not_connected' });
    if (state.failing) return json(route, 502, { error: 'unavailable' });
    switch (path) {
      case '/ui/api/session':
        return json(route, 200, { actor_id: actor, account: 'Ada Lovelace' });
      case '/ui/api/connection':
        state.sessions.clear();
        return json(route, 200, {});
      case '/ui/api/spaces':
        return json(route, 200, {
          spaces: [
            { id: 'mine', name: 'Ada Lovelace', kind: 'personal' },
            { id: 'empty', name: 'Shares', kind: 'shared' },
            { id: 'many', name: 'Archive', kind: 'project' },
          ],
        });
      case '/ui/api/files': {
        const id = url.searchParams.get('folder');
        return json(route, 200, { files: FOLDERS[id], more: id === 'many' });
      }
      case '/ui/api/search': {
        const query = url.searchParams.get('q').toLowerCase();
        const files = FILES.filter((f) => f.name.toLowerCase().includes(query)).slice(0, 50);
        return json(route, 200, { files: files.map((f) => ({ ...f, path: 'Reports/2026' })), more: files.length === 50 });
      }
      default: {
        const found = FILES.find((f) => f.id === path.split('/').at(-1));
        if (!found || found.id === 'notes') return json(route, 404, { error: 'not_found' });
        return json(route, 200, { url: `https://cloud.test/f/${found.id}`, name: found.name, mime_type: found.mime_type });
      }
    }
  });
  if (connected) {
    // What the picker kept from an earlier visit.
    await context.addInitScript((app) => {
      if (location.origin === app && !localStorage.getItem('seeded')) {
        localStorage.setItem('seeded', '1');
        localStorage.setItem('owncloud-session', 'kept');
      }
    }, APP);
  }
  await page.goto(`${WORKSPACE}/`);
  await page.locator('iframe[data-ready]').waitFor();
  return {
    picker: page.frameLocator('iframe'),
    state,
    closed: () => page.evaluate(() => window.picks),
    send: (event, data) => page.evaluate(([e, d]) => window.send(e, d), [event, data]),
    themeOf,
  };
}
