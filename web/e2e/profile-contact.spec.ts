import { expect, test, type BrowserContext } from '@playwright/test';

import { tokens } from './auth';
import { resetDatabase } from './database';

test.beforeEach(() => resetDatabase());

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

test('profile edit shows a field-level contact rejection without echoing it', async ({ page, context }) => {
  await useSession(context);
  await page.goto('/profile/edit');
  await expect(page.getByRole('heading', { name: 'Edit profile', level: 1 })).toBeVisible();

  await page.getByLabel('Display name').fill('Alex');
  await page.getByLabel('Short bio').fill('Call 07700 900123');
  await page.getByRole('button', { name: 'Save changes' }).click();

  const alert = page.getByRole('alert');
  await expect(alert).toBeVisible();
  await expect(alert).toContainText('bio: contact details are not allowed');
  await expect(alert).not.toContainText('07700');
  await expect(page).toHaveURL(/\/profile\/edit$/);
});
