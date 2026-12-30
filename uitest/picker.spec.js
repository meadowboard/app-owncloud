import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';
import { openPicker, THEMES } from './fakes.js';

const row = (picker, name) => picker.getByRole('listitem').getByRole('button', { name: new RegExp(`^${name}`) });
const heading = (picker, name) => picker.getByRole('heading', { level: 1, name, exact: true });

test('picks a file with the keyboard only', async ({ page }) => {
  const { picker, closed } = await openPicker(page);
  await expect(picker.getByRole('searchbox', { name: 'Search files' })).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(row(picker, 'Personal')).toBeFocused();
  await page.keyboard.press('Enter');
  // The focus goes to the name of the folder that opened.
  await expect(heading(picker, 'Personal')).toBeFocused();
  await expect(row(picker, 'Reports')).toBeVisible();
  await page.keyboard.press('Tab');
  await expect(row(picker, 'Reports')).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(heading(picker, 'Reports')).toBeFocused();
  await expect(row(picker, 'may.pdf')).toBeVisible();
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  await expect(row(picker, 'may.pdf')).toBeFocused();
  await page.keyboard.press('Enter');
  await expect.poll(closed).toEqual([{ url: 'https://cloud.test/f/may', name: 'may.pdf', mime_type: 'application/pdf' }]);
});

test('goes back up with the breadcrumbs', async ({ page }) => {
  const { picker } = await openPicker(page);
  await row(picker, 'Personal').click();
  await row(picker, 'Reports').click();
  await row(picker, '2026').click();
  await expect(row(picker, 'june.pdf')).toBeVisible();
  const folders = picker.getByRole('navigation', { name: 'Folders' });
  await expect(folders.getByRole('listitem')).toHaveText(['ownCloud', 'Personal', 'Reports', '2026']);
  await folders.getByRole('button', { name: 'Personal' }).click();
  await expect(heading(picker, 'Personal')).toBeFocused();
  await expect(row(picker, 'notes.md')).toBeVisible();
  await folders.getByRole('button', { name: 'ownCloud' }).click();
  await expect(row(picker, 'Archive')).toBeVisible();
});

test('searches while typing, and Escape first clears the search', async ({ page }) => {
  const { picker, closed } = await openPicker(page);
  await page.keyboard.type('JUNE');
  await expect(heading(picker, 'Search results')).toBeVisible();
  await expect(row(picker, 'june.pdf')).toContainText('Reports/2026');
  await expect(picker.getByRole('status')).toHaveText('1 result');
  await page.keyboard.press('Escape');
  await expect(picker.getByRole('searchbox')).toHaveValue('');
  await expect(row(picker, 'Personal')).toBeVisible();
  expect(await closed()).toEqual([]);
  await page.keyboard.press('Escape');
  await expect.poll(closed).toEqual([null]);
});

test('says when nothing is found and opens a folder that was', async ({ page }) => {
  const { picker } = await openPicker(page);
  await page.keyboard.type('nothing like it');
  await page.keyboard.press('Enter');
  await expect(picker.getByRole('main')).toContainText('No file or folder is named like “nothing like it”.');
  await picker.getByRole('searchbox').fill('reports');
  await row(picker, 'Reports').click();
  await expect(picker.getByRole('searchbox')).toHaveValue('');
  await expect(heading(picker, 'Reports')).toBeFocused();
  await expect(row(picker, 'may.pdf')).toBeVisible();
});

test('shows long folders in parts', async ({ page }) => {
  const { picker } = await openPicker(page);
  await row(picker, 'Archive').click();
  await expect(row(picker, 'scan 50.pdf')).toBeVisible();
  await expect(row(picker, 'scan 51.pdf')).toHaveCount(0);
  const note = picker.getByText('These are the first 120 files.');
  await picker.getByRole('button', { name: 'Show 50 more' }).click();
  await expect(row(picker, 'scan 51.pdf')).toBeFocused();
  await expect(note).toBeHidden();
  await picker.getByRole('button', { name: 'Show 20 more' }).click();
  await expect(row(picker, 'scan 101.pdf')).toBeFocused();
  await expect(note).toBeVisible();
  await expect(picker.getByRole('button', { name: /^Show/ })).toHaveCount(0);
});

test('says when a folder is empty, a file is gone or ownCloud is down', async ({ page }) => {
  const { picker, state, closed } = await openPicker(page);
  await row(picker, 'Shared with me').click();
  await expect(picker.getByText('This folder is empty.')).toBeVisible();
  await picker.getByRole('button', { name: 'ownCloud', exact: true }).click();
  await row(picker, 'Personal').click();
  await row(picker, 'notes.md').click();
  await expect(picker.getByRole('alert')).toContainText('It’s no longer there');
  state.failing = true;
  await picker.getByRole('button', { name: 'Try again' }).click();
  await expect(picker.getByRole('alert')).toContainText('ownCloud didn’t answer.');
  state.failing = false;
  await picker.getByRole('button', { name: 'Try again' }).click();
  await expect(row(picker, 'Reports')).toBeVisible();
  expect(await closed()).toEqual([]);
});

test('connects an account in a window, from the keyboard', async ({ page }) => {
  const { picker, state } = await openPicker(page, { connected: false });
  const button = picker.getByRole('button', { name: 'Connect ownCloud account' });
  await expect(button).toBeFocused();
  expect(state.requests).toEqual([]);
  await page.keyboard.press('Enter');
  await expect(row(picker, 'Personal')).toBeVisible();
  await expect(picker.getByText('Connected as Ada Lovelace')).toBeVisible();
  expect(state.connects).toBe(1);
  expect(Object.fromEntries(state.connectUrl.searchParams)).toEqual({ actor: '0193c9e2-0000-7000-8000-0000000000a1', locale: 'en' });
  // The browser stays connected.
  await page.reload();
  await expect(row(picker, 'Personal')).toBeVisible();
});

test('ignores the account of somebody else in Meadowboard', async ({ page }) => {
  const { picker } = await openPicker(page, { connected: false, signsInAs: 'Bob' });
  await picker.getByRole('button', { name: 'Connect ownCloud account' }).click();
  await expect(picker.getByRole('main')).toContainText('belongs to someone else in Meadowboard');
  await page.reload();
  await expect(picker.getByRole('button', { name: 'Connect ownCloud account' })).toBeVisible();
});

test('disconnects', async ({ page }) => {
  const { picker, state } = await openPicker(page);
  await picker.getByRole('button', { name: 'Disconnect ownCloud account' }).click();
  await expect(picker.getByRole('button', { name: 'Connect ownCloud account' })).toBeFocused();
  expect(state.requests).toContain('DELETE connection');
});

test('follows the theme and the language', async ({ page }) => {
  const { picker, send, themeOf } = await openPicker(page);
  const body = picker.locator('body');
  await expect(body).toHaveCSS('background-color', 'rgb(251, 251, 247)');
  await send('theme.changed', themeOf('dark'));
  await expect(body).toHaveCSS('background-color', 'rgb(12, 19, 15)');
  await send('locale.changed', { locale: 'en-XA' });
  await expect(row(picker, '\\[Personal')).toBeVisible();
});

test('has no text of its own in the pseudo-locale', async ({ page }) => {
  const { picker } = await openPicker(page, { locale: 'en-XA' });
  const texts = () =>
    picker.locator('main').evaluate((main) => {
      const walker = document.createTreeWalker(main, NodeFilter.SHOW_TEXT);
      const found = [];
      while (walker.nextNode()) if (!walker.currentNode.parentElement.closest('time')) found.push(walker.currentNode.data);
      for (const node of main.querySelectorAll('[aria-label], [placeholder]'))
        found.push(...['aria-label', 'placeholder'].map((name) => node.getAttribute(name)).filter(Boolean));
      return found.filter((text) => text.trim() && !text.startsWith('['));
    });
  await expect(row(picker, 'Archive')).toBeVisible();
  // Only the names of spaces, folders and files.
  expect(await texts()).toEqual(['Archive']);
  await row(picker, '\\[Personal').click();
  await expect(row(picker, 'Drafts')).toBeVisible();
  expect(await texts()).toEqual(['Reports', 'Drafts', 'notes.md']);
  await picker.getByRole('button', { name: 'Disconnect' }).click();
  await expect(picker.getByRole('button', { name: 'Connect ownCloud account' })).toBeVisible();
  expect(await texts()).toEqual([]);
});

for (const theme of [...Object.keys(THEMES), 'forced colours']) {
  test(`has no axe violations (${theme})`, async ({ page }) => {
    if (theme === 'forced colours') await page.emulateMedia({ forcedColors: 'active' });
    const { picker } = await openPicker(page, { theme: THEMES[theme] ? theme : 'light' });
    const check = async () => {
      const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice']).include('iframe').analyze();
      expect(violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)).toEqual([]);
    };
    await row(picker, 'Personal').click();
    await expect(row(picker, 'notes.md')).toBeVisible();
    await check();
    await picker.getByRole('searchbox').fill('june');
    await expect(row(picker, 'june.pdf')).toBeVisible();
    await check();
    await picker.getByRole('button', { name: 'Disconnect ownCloud account' }).click();
    await expect(picker.getByRole('button', { name: 'Connect ownCloud account' })).toBeVisible();
    await check();
  });
}

test('fits narrow windows and has targets that are large enough', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 480 });
  const { picker } = await openPicker(page);
  await row(picker, 'Personal').click();
  await expect(row(picker, 'notes.md')).toBeVisible();
  expect(await picker.locator('html').evaluate((html) => html.scrollWidth <= html.clientWidth)).toBe(true);
  for (const button of await picker.getByRole('button').all()) {
    const box = await button.boundingBox();
    expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(24);
  }
});
