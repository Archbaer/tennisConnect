import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

import { mockSignedIn, queueCard } from './fixtures';

function card(id: string, name: string, age = 31) {
  return queueCard(id, name, age);
}

async function mockDiscovery(page: Page, response: () => { cards: unknown[] }) {
  let loads = 0;
  await page.route('**/api/v1/discovery?**', (route) => {
    loads += 1;
    return route.fulfill({ json: { ...response(), next_cursor: null } });
  });
  return () => loads;
}

async function assertNoSeriousViolations(page: Page, label: string) {
  const results = await new AxeBuilder({ page }).analyze();
  const serious = results.violations.filter(
    (violation) => violation.impact === 'serious' || violation.impact === 'critical'
  );
  expect(
    serious,
    `${label}: ${JSON.stringify(serious.map((violation) => violation.id))}`
  ).toEqual([]);
}

test('Discover advances quietly for ordinary Like and Pass', async ({ page }) => {
  await mockSignedIn(page);
  const cards = [
    card('11111111-1111-4111-8111-111111111111', 'Priya', 31),
    card('33333333-3333-4333-8333-333333333333', 'Nadia', 32),
    card('55555555-5555-4555-8555-555555555555', 'Eve', 34)
  ];
  await mockDiscovery(page, () => ({ cards }));
  const sent: { action: string; source: string; target_id: string }[] = [];
  await page.route('**/api/v1/reactions', (route) => {
    const body = route.request().postDataJSON();
    sent.push(body);
    return route.fulfill({ json: { outcome: body.action === 'like' ? 'liked' : 'passed' } });
  });

  await page.goto('/discover');
  await expect(page.getByRole('heading', { name: 'Priya, 31' })).toBeVisible();
  await page.getByRole('button', { name: 'Like' }).click();
  await expect(page.locator('.toaster').getByText('Match request sent.')).toBeVisible();
  await expect(page.getByRole('dialog')).not.toBeVisible();
  await expect(page.getByRole('heading', { name: 'Nadia, 32' })).toBeVisible();

  await page.getByRole('button', { name: 'Pass' }).click();
  await expect(page.locator('.toaster').getByText('Pass saved.')).toBeVisible();
  await expect(page.getByRole('dialog')).not.toBeVisible();
  await expect(page.getByRole('heading', { name: 'Eve, 34' })).toBeVisible();
  expect(sent).toEqual([
    { target_id: cards[0].player.player_id, action: 'like', source: 'discover' },
    { target_id: cards[1].player.player_id, action: 'pass', source: 'discover' }
  ]);
});

test('Discover match locks input, shows green scene, updates badge and focuses next player', async ({ page }) => {
  await mockSignedIn(page);
  const cards = [
    card('11111111-1111-4111-8111-111111111111', 'Priya', 31),
    card('33333333-3333-4333-8333-333333333333', 'Nadia', 32)
  ];
  await mockDiscovery(page, () => ({ cards }));
  let release: () => void = () => {};
  const pending = new Promise<void>((resolve) => {
    release = resolve;
  });
  let requests = 0;
  let requestBody: { target_id: string; action: string; source: string } | null = null;
  await page.route('**/api/v1/reactions', async (route) => {
    requests += 1;
    requestBody = route.request().postDataJSON();
    await pending;
    await route.fulfill({
      json: { outcome: 'matched', match_id: '22222222-2222-4222-8222-222222222222' }
    });
  });

  await page.goto('/discover');
  const like = page.getByRole('button', { name: 'Like' });
  await expect(page.getByRole('heading', { name: 'Priya, 31' })).toBeVisible();
  await like.click();
  await expect(like).toBeDisabled();
  await expect(page.getByRole('button', { name: 'Pass' })).toBeDisabled();
  expect(requests).toBe(1);

  release();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('heading', { name: 'Match!' })).toBeVisible();
  await expect(dialog).toHaveAttribute('data-tone', 'like');
  await expect(dialog.locator('.striker-body')).toHaveCount(1);
  await expect(dialog.locator('.opponent-model')).toHaveCount(1);
  await expect(dialog.locator('.ball-flight')).toHaveCount(4);
  await expect(dialog.locator('#racket-string-grid')).toHaveCount(1);
  await assertNoSeriousViolations(page, 'match reaction dialog');

  await expect(dialog).toBeHidden({ timeout: 8000 });
  await expect(page).toHaveURL(/\/discover$/);
  await expect(page.getByRole('heading', { name: 'Nadia, 32' })).toBeFocused();
  await expect(page.getByRole('link', { name: 'Matches, new match' }).first()).toBeVisible();
  expect(requestBody).toEqual({
    target_id: cards[0].player.player_id,
    action: 'like',
    source: 'discover'
  });
});

test('Discover hidden-like Pass shows red missed scene and focuses next player', async ({ page }) => {
  await mockSignedIn(page);
  const cards = [
    card('11111111-1111-4111-8111-111111111111', 'Priya', 31),
    card('33333333-3333-4333-8333-333333333333', 'Nadia', 32)
  ];
  await mockDiscovery(page, () => ({ cards }));
  let sent: { target_id: string; action: string; source: string } | null = null;
  await page.route('**/api/v1/reactions', (route) => {
    sent = route.request().postDataJSON();
    return route.fulfill({ json: { outcome: 'missed_like' } });
  });

  await page.goto('/discover');
  const pass = page.getByRole('button', { name: 'Pass' });
  await expect(page.getByRole('heading', { name: 'Priya, 31' })).toBeVisible();
  await pass.focus();
  await page.keyboard.press('Enter');

  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('heading', { name: 'Missed match' })).toBeVisible();
  await expect(dialog).toHaveAttribute('data-tone', 'pass');
  await assertNoSeriousViolations(page, 'missed reaction dialog');
  await expect(dialog).toBeHidden({ timeout: 8000 });
  await expect(page.getByRole('heading', { name: 'Nadia, 32' })).toBeFocused();
  await expect(page.getByRole('link', { name: 'Matches, new match' })).toHaveCount(0);
  expect(sent).toEqual({
    target_id: cards[0].player.player_id,
    action: 'pass',
    source: 'discover'
  });
});

test('Discover server failure shows the real error without a success scene', async ({ page }) => {
  await mockSignedIn(page);
  const cards = [card('11111111-1111-4111-8111-111111111111', 'Priya', 31)];
  await mockDiscovery(page, () => ({ cards }));
  await page.route('**/api/v1/reactions', (route) =>
    route.fulfill({ status: 500, json: { error: 'Reaction could not be saved.' } })
  );

  await page.goto('/discover');
  await expect(page.getByRole('heading', { name: 'Priya, 31' })).toBeVisible();
  await page.getByRole('button', { name: 'Like' }).click();
  await expect(page.getByRole('alert')).toContainText('Reaction could not be saved.');
  await expect(page.getByRole('dialog')).not.toBeVisible();
  await expect(page.locator('.toaster').getByText('Match request sent.')).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'Priya, 31' })).toBeVisible();
});

test('Discover stale 409 reloads the queue without pretending success', async ({ page }) => {
  await mockSignedIn(page);
  const first = card('11111111-1111-4111-8111-111111111111', 'Priya', 31);
  const second = card('33333333-3333-4333-8333-333333333333', 'Nadia', 32);
  let loads = 0;
  await page.route('**/api/v1/discovery?**', (route) => {
    loads += 1;
    return route.fulfill({ json: { cards: loads === 1 ? [first] : [second], next_cursor: null } });
  });
  await page.route('**/api/v1/reactions', (route) =>
    route.fulfill({ status: 409, json: { error: 'That reaction was already recorded.' } })
  );

  await page.goto('/discover');
  await expect(page.getByRole('heading', { name: 'Priya, 31' })).toBeVisible();
  await page.getByRole('button', { name: 'Like' }).click();
  await expect(page.getByRole('alert')).toContainText('That reaction was already recorded.');
  await expect(page.getByRole('heading', { name: 'Nadia, 32' })).toBeVisible();
  expect(loads).toBeGreaterThanOrEqual(2);
  await expect(page.getByRole('dialog')).not.toBeVisible();
});

test('reduced motion shows a static result and advances after 650ms', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await mockSignedIn(page);
  const cards = [
    card('11111111-1111-4111-8111-111111111111', 'Priya', 31),
    card('33333333-3333-4333-8333-333333333333', 'Nadia', 32)
  ];
  await mockDiscovery(page, () => ({ cards }));
  await page.route('**/api/v1/reactions', (route) =>
    route.fulfill({
      json: { outcome: 'matched', match_id: '22222222-2222-4222-8222-222222222222' }
    })
  );

  await page.goto('/discover');
  await expect(page.getByRole('heading', { name: 'Priya, 31' })).toBeVisible();
  const started = Date.now();
  await page.getByRole('button', { name: 'Like' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('heading', { name: 'Match!' })).toBeVisible();
  const running = await dialog
    .locator('.ball-flight')
    .evaluateAll((elements) => elements.reduce((total, element) => total + element.getAnimations().length, 0));
  expect(running).toBe(0);
  await expect(dialog).toBeHidden({ timeout: 3000 });
  expect(Date.now() - started).toBeGreaterThanOrEqual(550);
  await expect(page.getByRole('heading', { name: 'Nadia, 32' })).toBeFocused();
});
