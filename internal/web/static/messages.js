// Messages from the app's catalogues, in the part of ICU MessageFormat
// they use: {name}, and {n, plural, one {…} other {…}} with #.

/** Loads the messages of a locale. What it lacks is in English. */
export async function loadMessages(locale) {
  const load = async (l) => {
    const response = await fetch(`../locales/${encodeURIComponent(l)}.json`);
    return response.ok ? response.json() : {};
  };
  const [en, own] = await Promise.all([load('en'), locale === 'en' ? {} : load(locale)]);
  const messages = { ...en, ...own };
  return (key, values = {}) => {
    const used = key in own ? locale : 'en';
    return format(messages[key] ?? key, used, values);
  };
}

export function format(message, locale, values) {
  let out = '';
  for (let i = 0; i < message.length; i += 1) {
    if (message[i] !== '{') {
      out += message[i];
      continue;
    }
    const end = closing(message, i);
    out += argument(message.slice(i + 1, end), locale, values);
    i = end;
  }
  return out;
}

function closing(text, open) {
  let depth = 0;
  for (let i = open; i < text.length; i += 1) {
    if (text[i] === '{') depth += 1;
    if (text[i] === '}') depth -= 1;
    if (depth === 0) return i;
  }
  return text.length;
}

function argument(source, locale, values) {
  const [, name, cases] = /^\s*(\w+)\s*(?:,\s*plural\s*,(.*))?$/s.exec(source) ?? [];
  const value = values[name];
  if (cases === undefined) {
    return typeof value === 'number' ? value.toLocaleString(locale) : String(value ?? '');
  }
  const branches = {};
  for (let i = 0; i < cases.length; ) {
    const open = cases.indexOf('{', i);
    if (open < 0) break;
    const end = closing(cases, open);
    branches[cases.slice(i, open).trim()] = cases.slice(open + 1, end);
    i = end + 1;
  }
  const branch =
    branches[`=${value}`] ?? branches[new Intl.PluralRules(locale).select(value)] ?? branches.other;
  return format(branch.replaceAll('#', value.toLocaleString(locale)), locale, values);
}
