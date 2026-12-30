// The app's side of Meadowboard's app bridge (specs/app-bridge.md in
// meadowboard/server): just the parts a file picker needs.

const envelope = (message) => ({ mb: 'app-bridge', v: 1, ...message });
const isBridge = (data) => typeof data === 'object' && data !== null && data.mb === 'app-bridge';

/**
 * Waits for Meadowboard to connect. Only the page around this one counts,
 * and only when it is the workspace's.
 */
export function connect(workspace) {
  return new Promise((resolve) => {
    const onMessage = (event) => {
      if (event.source !== window.parent || event.origin !== workspace) return;
      if (!isBridge(event.data) || event.data.type !== 'connect') return;
      const port = event.ports[0];
      if (event.data.version === null || !port) return;
      window.removeEventListener('message', onMessage);
      resolve(new Bridge(port, event.data));
    };
    window.addEventListener('message', onMessage);
    // It carries nothing, so it may go to anyone.
    window.parent.postMessage(envelope({ type: 'hello', versions: [1] }), '*');
  });
}

class Bridge {
  #port;
  #requests = 0;
  /** Called with the new locale when the person changes the language. */
  onLocale = () => {};

  constructor(port, { locale, theme, context }) {
    this.#port = port;
    this.locale = locale;
    this.actorId = context.actor_id;
    applyTheme(theme);
    port.onmessage = ({ data }) => {
      if (!isBridge(data) || data.type !== 'event') return;
      if (data.event === 'theme.changed') applyTheme(data.data);
      if (data.event === 'locale.changed') this.onLocale(data.data.locale);
    };
  }

  ready() {
    this.#port.postMessage(envelope({ type: 'ready' }));
  }

  /** Closes the dialog, with the picked file or without one. */
  close(result) {
    this.#requests += 1;
    this.#port.postMessage(
      envelope({
        type: 'request',
        id: `close-${this.#requests}`,
        method: 'dialog.close',
        params: result ? { result } : {},
      }),
    );
  }
}

function applyTheme(theme) {
  const root = document.documentElement;
  root.dataset.theme = theme.name;
  for (const [name, value] of Object.entries(theme.tokens ?? {})) {
    if (/^--mb-[a-z0-9-]+$/.test(name)) root.style.setProperty(name, value);
  }
}
