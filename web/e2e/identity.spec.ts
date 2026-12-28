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

test('all avatar and racquet catalogue assets load from the Go-served production build', async ({
  page,
  context
}) => {
  await useSession(context);
  const avatarResponse = await page.request.get('/api/v1/avatars');
  expect(avatarResponse.ok()).toBeTruthy();
  const { avatars } = (await avatarResponse.json()) as {
    avatars: { id: string; url: string; label: string }[];
  };
  expect(avatars).toHaveLength(8);
  expect(avatars.map((avatar) => avatar.id)).toEqual([
    'portrait-01',
    'portrait-02',
    'portrait-03',
    'portrait-04',
    'portrait-05',
    'portrait-06',
    'portrait-07',
    'portrait-08'
  ]);
  for (const avatar of avatars) {
    expect(avatar.label.trim().length).toBeGreaterThan(0);
    expect(avatar.url).toMatch(/^\/avatars\/portrait-\d{2}\.svg$/);
    const asset = await page.request.get(avatar.url);
    expect(asset.status(), avatar.url).toBe(200);
    expect(asset.headers()['content-type']).toContain('image/svg+xml');
    expect(await asset.text()).toContain('<svg');
  }

  const racquetResponse = await page.request.get('/api/v1/racquets');
  expect(racquetResponse.ok()).toBeTruthy();
  const { racquets } = (await racquetResponse.json()) as {
    racquets: { id: string; brand: string; model: string; icon_url: string }[];
  };
  expect(racquets).toHaveLength(7);
  for (const racquet of racquets) {
    expect(racquet.brand.trim().length).toBeGreaterThan(0);
    expect(racquet.model.trim().length).toBeGreaterThan(0);
    expect(racquet.icon_url).toMatch(/^\/racquets\/[a-z0-9-]+\.svg$/);
    const asset = await page.request.get(racquet.icon_url);
    expect(asset.status(), racquet.icon_url).toBe(200);
    expect(asset.headers()['content-type']).toContain('image/svg+xml');
    expect(await asset.text()).toContain('<svg');
  }

  await page.goto('/profile/edit');
  await expect(page.getByRole('heading', { name: 'Edit profile', level: 1 })).toBeVisible();
  for (const avatar of avatars) {
    await expect(page.getByRole('radio', { name: avatar.label })).toBeVisible();
  }
  for (const racquet of racquets) {
    await expect(
      page.getByRole('checkbox', { name: `${racquet.brand} ${racquet.model}` })
    ).toBeVisible();
  }
});

test('profile portrait and racquet selections persist across reload', async ({ page, context }) => {
  await useSession(context);
  await page.goto('/profile/edit');
  await expect(page.getByRole('heading', { name: 'Edit profile', level: 1 })).toBeVisible();
  await expect(page.getByRole('radio', { name: 'Twilight court portrait' })).toBeVisible();
  await page.getByRole('radio', { name: 'Twilight court portrait' }).check();
  await page.getByLabel('Display name').fill('Alex');

  const babolatRow = page.locator('.racquet-row').filter({ hasText: 'Babolat Pure Drive' });
  await babolatRow.getByRole('checkbox').uncheck();
  const yonexRow = page.locator('.racquet-row').filter({ hasText: 'Yonex EZONE 98' });
  await yonexRow.getByRole('checkbox').check();
  await yonexRow.getByRole('radio', { name: 'Preferred' }).check();

  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page).toHaveURL(/\/profile$/);
  await expect(page.getByRole('heading', { name: 'You', level: 1 })).toBeVisible();
  await expect(page.locator('.profile-portrait img')).toHaveAttribute('src', '/avatars/portrait-06.svg');
  await expect(page.getByText('Yonex EZONE 98 · preferred', { exact: true })).toBeVisible();
  await expect(page.getByText('Babolat Pure Drive', { exact: true })).toHaveCount(0);

  await page.reload();
  await expect(page.locator('.profile-portrait img')).toHaveAttribute('src', '/avatars/portrait-06.svg');
  await expect(page.getByText('Yonex EZONE 98 · preferred', { exact: true })).toBeVisible();
  await expect(page.getByText('Wilson Blade 98', { exact: true })).toBeVisible();
});

test('onboarding portrait and racquet selections persist across reload', async ({ page, context }) => {
  await useSession(context);
  let created = false;
  await page.route('**/api/v1/profile', async (route) => {
    if (route.request().method() === 'GET' && !created) {
      await route.fulfill({ status: 404, json: { error: 'not found' } });
      return;
    }
    const response = await route.fetch();
    if (route.request().method() === 'PUT' && response.ok()) created = true;
    await route.fulfill({ response });
  });

  await page.goto('/onboarding');
  await expect(page.getByRole('heading', { name: 'Build your player card' })).toBeVisible();
  await expect(page.getByRole('radio', { name: 'Blue court portrait' })).toBeVisible();
  await page.getByLabel('Display name').fill('Alex');
  await page.getByRole('radio', { name: 'Blue court portrait' }).check();
  const yonexRow = page.locator('.racquet-row').filter({ hasText: 'Yonex EZONE 98' });
  await yonexRow.getByRole('checkbox').check();
  await page.getByRole('button', { name: 'Save and continue' }).click();
  await expect(page.getByRole('heading', { name: 'Where you play' })).toBeVisible();

  await page.reload();
  await expect(page.getByRole('heading', { name: 'Where you play' })).toBeVisible();
  await page.goto('/profile');
  await expect(page.getByRole('heading', { name: 'You', level: 1 })).toBeVisible();
  await expect(page.locator('.profile-portrait img')).toHaveAttribute('src', '/avatars/portrait-02.svg');
  await expect(page.getByText('Yonex EZONE 98', { exact: true })).toBeVisible();
});
