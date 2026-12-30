// The picker's API, and the session it uses. The browser keeps the session
// apart for every site the picker is shown on.

const KEY = 'owncloud-session';
let session = null;
try {
  session = localStorage.getItem(KEY);
} catch {
  // Storage is off: the session lasts as long as the picker is open.
}

export function setSession(token) {
  session = token;
  try {
    if (token) localStorage.setItem(KEY, token);
    else localStorage.removeItem(KEY);
  } catch {
    // As above.
  }
}

/** A refused request. code is not_connected, not_found or unavailable. */
export class ApiError extends Error {
  constructor(code) {
    super(code);
    this.code = code;
  }
}

async function call(method, path, signal) {
  if (!session) throw new ApiError('not_connected');
  let response;
  try {
    response = await fetch(`api/${path}`, {
      method,
      signal,
      credentials: 'omit',
      headers: { Authorization: `Bearer ${session}` },
    });
  } catch (error) {
    if (signal?.aborted) throw error;
    throw new ApiError('unavailable');
  }
  if (response.ok) return response.json();
  throw new ApiError({ 401: 'not_connected', 404: 'not_found' }[response.status] ?? 'unavailable');
}

export const api = {
  session: () => call('GET', 'session'),
  disconnect: () => call('DELETE', 'connection'),
  spaces: (signal) => call('GET', 'spaces', signal),
  folder: (id, signal) => call('GET', `files?folder=${encodeURIComponent(id)}`, signal),
  search: (query, signal) => call('GET', `search?q=${encodeURIComponent(query)}`, signal),
  file: (id, signal) => call('GET', `files/${encodeURIComponent(id)}`, signal),
};
