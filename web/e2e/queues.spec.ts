import { expect, test, type BrowserContext } from '@playwright/test';

import { tokens } from './auth';
import { resetDatabase } from './database';

async function useSession(context: BrowserContext) {
  await context.addCookies([
    {
      name: 'tennisconnect_session',
      value: tokens().player,
      url: 'http://127.0.0.1:4173',
      httpOnly: true,
      sameSite: 'Lax'
    }
  ]);
}

test.beforeEach(() => resetDatabase());
test.afterEach(() => resetDatabase());

test('Likes you match persists through the real API and syncs Discover and Matches', async ({
  page,
  context
}) => {
  await useSession(context);
  await page.goto('/likes');
  await expect(page.getByRole('heading', { name: /Navya/ })).toBeVisible();
  await expect(page.getByText('Yonex EZONE 98')).toBeVisible();
  await expect(page.locator('.sidebar-nav a[href="/likes"] .nav-count')).toHaveText('1');

  await page.getByRole('button', { name: 'Like' }).click();
  const scene = page.getByRole('dialog');
  await expect(scene.getByRole('heading', { name: 'Match!' })).toBeVisible();
  await expect(scene).toBeHidden({ timeout: 8000 });
  await expect(page).toHaveURL(/\/likes$/);
  await expect(page.getByRole('heading', { level: 1, name: 'Likes you' })).toBeFocused();
  await expect(page.getByRole('heading', { name: 'No pending likes' })).toBeVisible();
  await expect(page.locator('.sidebar-nav a[href="/likes"] .nav-count')).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'Matches, new match' }).first()).toBeVisible();

  await page.goto('/discover');
  await expect(page.getByRole('heading', { name: 'Players near you' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'No one in range right now' })).toBeVisible();
  await expect(page.getByRole('heading', { name: /Navya/ })).toHaveCount(0);

  await page.goto('/matches');
  await expect(page.getByRole('heading', { name: 'Matches', level: 1 })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Navya', exact: true })).toBeVisible();
});

test('Discover Pass on a hidden incoming like shows Missed match and clears Likes you', async ({
  page,
  context
}) => {
  await useSession(context);
  await page.goto('/discover');
  await expect(page.getByRole('heading', { name: /Navya/ })).toBeVisible();
  await expect(page.locator('.sidebar-nav a[href="/likes"] .nav-count')).toHaveText('1');

  await page.getByRole('button', { name: 'Pass' }).click();
  const scene = page.getByRole('dialog');
  await expect(scene.getByRole('heading', { name: 'Missed match' })).toBeVisible();
  await expect(scene).toHaveAttribute('data-tone', 'pass');
  await expect(scene).toBeHidden({ timeout: 8000 });
  await expect(page).toHaveURL(/\/discover$/);
  await expect(page.getByRole('heading', { name: 'No one in range right now' })).toBeVisible();
  await expect(page.locator('.sidebar-nav a[href="/likes"] .nav-count')).toHaveCount(0);

  await page.goto('/likes');
  await expect(page.getByRole('heading', { name: 'No pending likes' })).toBeVisible();
});

test('Likes you Pass shows Passed and removes the player from Discover', async ({ page, context }) => {
  await useSession(context);
  await page.goto('/likes');
  await expect(page.getByRole('heading', { name: /Navya/ })).toBeVisible();
  await page.getByRole('button', { name: 'Pass' }).click();
  const scene = page.getByRole('dialog');
  await expect(scene.getByRole('heading', { name: 'Passed' })).toBeVisible();
  await expect(scene).toBeHidden({ timeout: 8000 });
  await expect(page.getByRole('heading', { name: 'No pending likes' })).toBeVisible();
  await expect(page.locator('.sidebar-nav a[href="/likes"] .nav-count')).toHaveCount(0);

  await page.goto('/discover');
  await expect(page.getByRole('heading', { name: 'No one in range right now' })).toBeVisible();
  await expect(page.getByRole('heading', { name: /Navya/ })).toHaveCount(0);
});
