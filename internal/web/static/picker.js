// The file picker: it connects the person's ownCloud account, lets them
// browse and search their files, and hands the link of the one they pick
// to Meadowboard.
import { ApiError, api, setSession } from './api.js';
import { connect } from './bridge.js';
import { loadMessages } from './messages.js';

/** Rows shown before "Show more". */
const PAGE = 50;
const SEARCH_DELAY = 300;
const LOADING_DELAY = 300;

const root = document.documentElement;
const main = document.getElementById('main');
const status = document.getElementById('status');

let bridge;
let t;
let account = '';
/** The folders from the top to the open one. */
let trail = [];
let query = '';
/** Stops what the picker is loading when the person goes elsewhere. */
let loading = new AbortController();

/** Makes an element. Attributes that are undefined or false are left out. */
function el(tag, attributes = {}, ...children) {
  const node = document.createElement(tag);
  for (const [name, value] of Object.entries(attributes)) {
    if (name.startsWith('on')) node.addEventListener(name.slice(2), value);
    else if (value !== undefined && value !== false) node.setAttribute(name, value === true ? '' : value);
  }
  node.append(...children.filter((child) => child !== undefined && child !== false));
  return node;
}

const ICONS = {
  folder: 'M3 6.5A1.5 1.5 0 0 1 4.5 5h4l2 2.5h9A1.5 1.5 0 0 1 21 9v8.5a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 17.5z',
  file: 'M6 3.5h8l4.5 4.5v12.5h-12.5zM14 3.5v4.5h4.5',
  open: 'm9.5 6 6 6-6 6',
};

function icon(name) {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('class', `icon icon-${name}`);
  const path = document.createElementNS('http://www.w3.org/2000/svg', 'path');
  path.setAttribute('d', ICONS[name]);
  svg.append(path);
  return svg;
}

function say(text) {
  status.textContent = text;
}

/** Runs load and shows what it returns, unless the person went elsewhere meanwhile. */
async function show(target, load, render) {
  loading.abort();
  const mine = (loading = new AbortController());
  const slow = setTimeout(() => {
    say(t('picker.loading'));
    target.replaceChildren(el('p', { class: 'quiet', 'aria-hidden': 'true' }, t('picker.loading')));
  }, LOADING_DELAY);
  try {
    const result = await load(mine.signal);
    if (mine.signal.aborted) return;
    say('');
    target.replaceChildren(...render(result));
  } catch (error) {
    if (mine.signal.aborted) return;
    fail(target, error, () => show(target, load, render));
  } finally {
    clearTimeout(slow);
  }
}

/** Shows what went wrong. Without a connection, that is the way to connect. */
function fail(target, error, retry) {
  say('');
  if (error instanceof ApiError && error.code === 'not_connected') {
    setSession(null);
    showConnect();
    return;
  }
  const code = error instanceof ApiError && error.code === 'not_found' ? 'notFound' : 'unavailable';
  target.replaceChildren(
    el('div', { class: 'problem', role: 'alert' },
      el('p', {}, t(`picker.error.${code}`)),
      el('button', { type: 'button', class: 'button', onclick: retry }, t('picker.retry'))),
  );
}

// Connecting

let popup = null;

function showConnect(problem) {
  loading.abort();
  const message = el('p', { class: 'quiet', role: 'status' }, problem ?? '');
  const button = el('button', { type: 'button', class: 'button primary' }, t('picker.connect.button'));
  button.addEventListener('click', () => {
    const url = new URL('../connect', document.baseURI);
    url.search = new URLSearchParams({ actor: bridge.actorId, locale: bridge.locale });
    // The window tells this one when it is done, so it has to know it.
    popup = window.open(url, 'owncloud-connect', 'popup,width=520,height=720');
    message.textContent = t(popup ? 'picker.connect.waiting' : 'picker.connect.blocked');
  });
  main.replaceChildren(el('h1', { class: 'hidden' }, t('app.name')), el('div', { class: 'connect' }, el('p', {}, t('picker.connect.text')), button, message));
  focusFirst();
}

/** Puts the focus on the search field, or on the button that connects. */
function focusFirst() {
  main.querySelector('.search, .primary')?.focus();
}

// Meadowboard moves the focus into this frame once it is ready. Until then
// browsers don't let the frame take it.
window.addEventListener('focus', () => {
  if (document.activeElement === document.body) focusFirst();
});

window.addEventListener('message', async (event) => {
  // Only the app's own pages have this origin. The window may already be
  // closed, so event.source can't be compared.
  if (event.origin !== window.location.origin || !popup) return;
  if (event.data?.type !== 'owncloud-connected' || typeof event.data.token !== 'string') return;
  popup = null;
  setSession(event.data.token);
  await start(true);
});

/** Opens the files when this browser is connected, and else asks to connect. */
async function start(justConnected = false) {
  try {
    const session = await api.session();
    if (session.actor_id !== bridge.actorId) {
      // Somebody else used this browser before, or signed in just now.
      setSession(null);
      showConnect(justConnected ? t('picker.connect.other') : undefined);
      return;
    }
    account = session.account;
    trail = [];
    query = '';
    showFiles();
    focusFirst();
  } catch (error) {
    fail(main, error, () => start(justConnected));
  }
}

// Files

let content;
let breadcrumbs;

function showFiles() {
  let timer;
  const search = el('input', {
    type: 'search',
    id: 'search',
    class: 'search',
    'aria-label': t('picker.search'),
    placeholder: t('picker.search'),
    autocomplete: 'off',
    maxlength: '200',
    value: query,
  });
  const changed = () => {
    clearTimeout(timer);
    if (search.value.trim() === query) return;
    query = search.value.trim();
    open();
  };
  search.addEventListener('input', () => {
    clearTimeout(timer);
    timer = setTimeout(changed, SEARCH_DELAY);
  });
  search.addEventListener('keydown', (event) => {
    if (event.key === 'Enter') changed();
    if (event.key === 'Escape' && search.value) {
      // The first Escape clears the search, the next one closes the dialog.
      event.preventDefault();
      search.value = '';
      changed();
    }
  });
  breadcrumbs = el('nav', { 'aria-label': t('picker.breadcrumbs') });
  content = el('div', { class: 'content' });
  main.replaceChildren(
    search,
    breadcrumbs,
    content,
    el('footer', {},
      account ? el('span', { class: 'quiet' }, t('picker.account', { account })) : undefined,
      el('button', { type: 'button', class: 'button', onclick: disconnect }, t('picker.disconnect'))),
  );
  open();
}

async function disconnect() {
  try {
    await api.disconnect();
    setSession(null);
    showConnect();
  } catch (error) {
    fail(content, error, disconnect);
  }
}

/** Goes to a folder; at is how many folders deep it is. */
function go(at, folder) {
  trail = folder ? [...trail.slice(0, at), folder] : trail.slice(0, at);
  query = '';
  main.querySelector('input').value = '';
  open();
  // The button that was pressed is gone, so say where the person is now.
  breadcrumbs.querySelector('h1').focus();
}

/** Shows the search or the open folder. */
function open() {
  if (query) {
    breadcrumbs.replaceChildren(el('ol', {}, crumb(0), heading(t('picker.results.title'))));
    const searched = query;
    show(content, (signal) => api.search(searched, signal), ({ files, more }) => {
      say(files.length ? t('picker.results.count', { count: files.length }) : t('picker.results.none', { query: searched }));
      if (!files.length) return [el('p', { class: 'quiet' }, t('picker.results.none', { query: searched }))];
      return rows(files, fileRow, more && t('picker.results.more', { count: files.length }));
    });
    return;
  }
  const folder = trail.at(-1);
  breadcrumbs.replaceChildren(
    el('ol', {}, ...trail.map((_, at) => crumb(at)), heading(folder ? folder.name : t('app.name'))),
  );
  if (!folder) {
    show(content, api.spaces, ({ spaces }) => rows(spaces.map(named), spaceRow));
    return;
  }
  show(content, (signal) => api.folder(folder.id, signal), ({ files, more }) => {
    if (!files.length) return [el('p', { class: 'quiet' }, t('picker.folder.empty'))];
    return rows(files, fileRow, more && t('picker.folder.more', { count: files.length }));
  });
}

/** A link to the folder at a depth; 0 is the list of spaces. */
function crumb(at) {
  const name = at === 0 ? t('app.name') : trail[at - 1].name;
  return el('li', {}, el('button', { type: 'button', class: 'crumb', onclick: () => go(at) }, name), icon('open'));
}

function heading(text) {
  return el('li', {}, el('h1', { tabindex: '-1' }, text));
}

function named(space) {
  const own = { personal: 'picker.space.personal', shared: 'picker.space.shared' }[space.kind];
  return { id: space.id, name: own ? t(own) : space.name };
}

function spaceRow(space) {
  return row(space, 'folder', () => go(0, space));
}

function fileRow(file) {
  if (!file.folder) return row(file, 'file', () => pick(file));
  return row(file, 'folder', () => {
    // A folder that was searched for opens right below the top.
    go(query ? 0 : trail.length, { id: file.id, name: file.name });
  });
}

function row(entry, kind, onclick) {
  const modified = entry.modified && kind === 'file' ? new Date(entry.modified) : undefined;
  return el('li', {},
    el('button', { type: 'button', class: 'row', onclick },
      icon(kind),
      el('span', { class: 'name' },
        el('span', { dir: 'auto' }, entry.name),
        query && entry.path ? el('span', { class: 'quiet', dir: 'auto' }, entry.path) : undefined),
      modified
        ? el('time', { class: 'quiet', datetime: entry.modified }, modified.toLocaleDateString(bridge.locale, { dateStyle: 'medium' }))
        : undefined,
      kind === 'folder' ? icon('open') : undefined));
}

/** The first rows, a button for more, and a note when even those aren't all. */
function rows(entries, make, note) {
  const list = el('ul', {}, ...entries.slice(0, PAGE).map(make));
  if (entries.length <= PAGE) return note ? [list, el('p', { class: 'quiet' }, note)] : [list];
  let shown = PAGE;
  const label = () => t('picker.showMore', { count: Math.min(PAGE, entries.length - shown) });
  const more = el('button', { type: 'button', class: 'button' }, label());
  const end = note ? [el('p', { class: 'quiet', hidden: true }, note)] : [];
  more.addEventListener('click', () => {
    const added = entries.slice(shown, shown + PAGE).map(make);
    list.append(...added);
    shown += added.length;
    added[0].querySelector('button').focus();
    if (shown < entries.length) {
      more.textContent = label();
      return;
    }
    more.remove();
    for (const node of end) node.hidden = false;
  });
  return [list, more, ...end];
}

/** Attaches a file: Meadowboard gets its link and closes the dialog. */
async function pick(file) {
  loading.abort();
  const mine = (loading = new AbortController());
  say(t('picker.adding', { name: file.name }));
  content.setAttribute('aria-busy', 'true');
  try {
    const result = await api.file(file.id, mine.signal);
    if (!mine.signal.aborted) bridge.close(result);
  } catch (error) {
    if (!mine.signal.aborted) fail(content, error, open);
  } finally {
    content.removeAttribute('aria-busy');
  }
}

// Start

async function useLocale(locale) {
  bridge.locale = locale;
  t = await loadMessages(locale);
  root.lang = locale;
  const info = new Intl.Locale(locale);
  root.dir = (info.getTextInfo?.() ?? info.textInfo)?.direction ?? 'ltr';
}

document.addEventListener('keydown', (event) => {
  if (event.key === 'Escape' && !event.defaultPrevented) bridge?.close();
});

bridge = await connect(root.dataset.workspace);
await useLocale(bridge.locale);
bridge.onLocale = async (locale) => {
  await useLocale(locale);
  if (breadcrumbs?.isConnected) showFiles();
  else await start();
};
await start();
bridge.ready();
