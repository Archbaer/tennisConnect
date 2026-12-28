import AxeBuilder from '@axe-core/playwright';
import { expect, test, type BrowserContext, type Page } from '@playwright/test';

import { tokens } from './auth';
import { resetDatabase } from './database';

const signedInPages = [
  { path: '/', heading: 'Players near you' },
  { path: '/discover', heading: 'Players near you' },
  { path: '/likes', heading: 'Likes you' },
  { path: '/matches', heading: 'Matches' },
  { path: '/profile', heading: 'You' },
  { path: '/settings', heading: 'Settings' },
  { path: '/profile/edit', heading: 'Edit profile' },
  { path: '/profile/play-times', heading: 'Play times' },
  { path: '/account/export', heading: 'Download your data' },
  { path: '/account/delete', heading: 'Delete account' },
  { path: '/onboarding', heading: 'Build your player card' },
  { path: '/chat-policy', heading: 'Chat privacy & safety' },
  { path: '/appeal', heading: /No suspension|Your account is suspended/ }
] as const;

const signedOutPages = [
  { path: '/reviewer', heading: 'Reviewer console' },
  { path: '/register', heading: 'Confirm your age' },
  { path: `/register?token=${'A'.repeat(43)}`, heading: 'Confirm your age' },
  { path: '/check-inbox', heading: 'Check your inbox' }
] as const;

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

async function useTheme(page: Page, theme: 'light' | 'dark') {
  // initTheme() sets data-bs-theme in the layout's onMount, so its presence
  // proves hydration finished before axe runs.
  await expect(page.locator('html')).toHaveAttribute('data-bs-theme', /light|dark/);
  if ((await page.locator('html').getAttribute('data-bs-theme')) === theme) return;
  const name = theme === 'dark' ? 'Use dark theme' : 'Use light theme';
  await page.getByRole('button', { name }).click();
  await expect(page.locator('html')).toHaveAttribute('data-bs-theme', theme);
}

function nextControlKey(page: Page): string {
  const webkitMac =
    page.context().browser()?.browserType().name() === 'webkit' && process.platform === 'darwin';
  // macOS WebKit mirrors Safari's full-keyboard-access chord; Linux WebKit and
  // Chromium traverse every control with plain Tab.
  return webkitMac ? 'Alt+Tab' : 'Tab';
}

async function assertNoSeriousViolations(page: Page, label: string) {  // Theme colours and page transitions animate; measure the settled frame.
  await page.evaluate(() =>
    Promise.all(document.getAnimations().map((animation) => animation.finished.catch(() => undefined)))
  );
  const results = await new AxeBuilder({ page }).analyze();
  const serious = results.violations.filter(
    (violation) => violation.impact === 'serious' || violation.impact === 'critical'
  );
  expect(
    serious,
    `${label}: ${JSON.stringify(
      serious.map((violation) => ({ id: violation.id, targets: violation.nodes.map((node) => node.target) }))
    )}`
  ).toEqual([]);
}

async function checkPageThemes(page: Page, path: string, heading: string | RegExp) {
  await page.goto(path);
  await expect(page.getByRole('heading', { level: 1, name: heading })).toBeVisible();

  await useTheme(page, 'light');
  await assertNoSeriousViolations(page, `${path} (light)`);

  await useTheme(page, 'dark');
  await assertNoSeriousViolations(page, `${path} (dark)`);

  await useTheme(page, 'light');
}

test.describe('signed-in axe coverage', () => {
  test.beforeEach(async ({ context }) => {
    resetDatabase();
    await useSession(context);
  });

  for (const { path, heading } of signedInPages) {
    test(`${path} has no serious accessibility violations in light or dark`, async ({ page }) => {
      await checkPageThemes(page, path, heading);
    });
  }

  test('/dashboard has no serious accessibility violations in light or dark', async ({ page }) => {
    await page.goto('/dashboard');
    await expect(page.getByRole('heading', { level: 2, name: 'Matches over time' })).toBeVisible();
    await useTheme(page, 'light');
    await assertNoSeriousViolations(page, '/dashboard (light)');
    await useTheme(page, 'dark');
    await assertNoSeriousViolations(page, '/dashboard (dark)');
  });

  test('/discover/[id] has no serious accessibility violations in light or dark', async ({ page }) => {
    const response = await page.request.get('/api/v1/discovery?radius=10');
    expect(response.ok()).toBeTruthy();
    const body = (await response.json()) as { cards: { player: { player_id: string } }[] };
    expect(body.cards.length).toBeGreaterThan(0);
    await checkPageThemes(page, `/discover/${body.cards[0].player.player_id}`, /.+/);
  });

  test('/matches/[id] and /matches/[id]/new have no serious violations', async ({ page }) => {
    const matchID = '00000000-0000-4000-8000-000000000301';
    await checkPageThemes(page, `/matches/${matchID}`, /.+/);
    await page.goto(`/matches/${matchID}/new`);
    await expect(
      page.getByRole('heading', { level: 1, name: /You're both in|This match is closed/ })
    ).toBeVisible();
    await useTheme(page, 'light');
    await assertNoSeriousViolations(page, '/matches/[id]/new (light)');
    await useTheme(page, 'dark');
    await assertNoSeriousViolations(page, '/matches/[id]/new (dark)');
  });
});

test.describe('keyboard and focus', () => {
  test.beforeEach(async ({ context }) => {
    resetDatabase();
    await useSession(context);
  });

  test('skip link is first tab stop and moves focus into main', async ({ page }) => {
    await page.goto('/discover');
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    await page.keyboard.press(nextControlKey(page));
    const focused = page.getByRole('link', { name: 'Skip to content' });
    await expect(focused).toBeFocused();
    await page.keyboard.press('Enter');
    await page.keyboard.press(nextControlKey(page));
    const active = await page.evaluate(() => {
      const el = document.activeElement;
      return el ? { tag: el.tagName, inMain: !!el.closest('#main') } : null;
    });
    expect(active?.inMain).toBe(true);
  });

  test('tabbing through settings reaches distinct interactive controls', async ({ page }) => {
    await page.goto('/settings');
    await expect(page.getByRole('heading', { level: 1, name: 'Settings' })).toBeVisible();
    const seen = new Set<string>();
    for (let i = 0; i < 12; i++) {
      await page.keyboard.press(nextControlKey(page));
      const info = await page.evaluate(() => {
        const el = document.activeElement;
        if (!el || el.tagName === 'BODY') return null;
        const style = getComputedStyle(el);
        return {
          key: `${el.tagName}:${el.getAttribute('aria-label') ?? el.textContent?.trim().slice(0, 24) ?? ''}`,
          hasVisibleFocus: style.outlineStyle !== 'none' || style.boxShadow !== 'none'
        };
      });
      if (info) seen.add(info.key);
    }
    expect(seen.size).toBeGreaterThanOrEqual(5);
  });
});

test.describe('signed-out axe coverage', () => {
  test.beforeEach(async ({ page }) => {
    await page.route('**/api/v1/account/recovery', (route) =>
      route.fulfill({ json: { recover_until: '2026-12-24T12:00:00Z' } })
    );
  });

  for (const { path, heading } of signedOutPages) {
    test(`${path} has no serious accessibility violations in light or dark`, async ({ page }) => {
      await checkPageThemes(page, path, heading);
    });
  }

  test('/account/recovery has no serious accessibility violations in light or dark', async ({ page }) => {
    await checkPageThemes(page, '/account/recovery', /scheduled for deletion/i);
  });
});
