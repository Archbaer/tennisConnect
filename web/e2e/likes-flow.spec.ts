import { expect, test, type Page } from '@playwright/test';

import { mockSignedIn, queueCard } from './fixtures';

type QueueCard = ReturnType<typeof queueCard>;

function card(id: string, name: string, age = 31) {
  return queueCard(id, name, age);
}

async function mockQueue(page: Page, state: { cards: QueueCard[] }) {
  let loads = 0;
  await page.route('**/api/v1/likes/incoming?**', (route) => {
    loads += 1;
    const url = new URL(route.request().url());
    const cards = url.searchParams.get('cursor') ? [] : state.cards;
    return route.fulfill({
      json: { cards, next_cursor: null, pending_count: state.cards.length }
    });
  });
  return () => loads;
}

test('Likes you uses known queue source and red Passed scene', async ({ page }) => {
  await mockSignedIn(page);
  const state = {
    cards: [
      card('11111111-1111-4111-8111-111111111111', 'Priya'),
      card('33333333-3333-4333-8333-333333333333', 'Nadia')
    ]
  };
  await mockQueue(page, state);
  const firstID = state.cards[0].player.player_id;
  let sent: { target_id: string; action: string; source: string } | null = null;
  await page.route('**/api/v1/reactions', async (route) => {
    sent = route.request().postDataJSON();
    state.cards = state.cards.filter((item) => item.player.player_id !== sent?.target_id);
    await route.fulfill({ json: { outcome: 'passed' } });
  });

  await page.goto('/likes');
  await expect(page.getByRole('heading', { name: 'Priya, 31' })).toBeVisible();
  await expect(page.locator('.sidebar-nav a[href="/likes"] .nav-count')).toHaveText('2');
  await page.getByRole('button', { name: 'Pass' }).click();
  const scene = page.getByRole('dialog');
  await expect(scene.getByRole('heading', { name: 'Passed' })).toBeVisible();
  await expect(scene).toHaveAttribute('data-tone', 'pass');
  await expect(scene).toBeHidden({ timeout: 8000 });
  await expect(page).toHaveURL(/\/likes$/);
  await expect(page.getByRole('heading', { name: 'Nadia, 31' })).toBeFocused();
  await expect(page.locator('.sidebar-nav a[href="/likes"] .nav-count')).toHaveText('1');
  expect(sent).toEqual({
    target_id: firstID,
    action: 'pass',
    source: 'likes'
  });
});

test('Likes you ordinary Like advances quietly and updates the shared count', async ({ page }) => {
  await mockSignedIn(page);
  const state = {
    cards: [
      card('11111111-1111-4111-8111-111111111111', 'Priya'),
      card('33333333-3333-4333-8333-333333333333', 'Nadia')
    ]
  };
  await mockQueue(page, state);
  const firstID = state.cards[0].player.player_id;
  let sent: { target_id: string; action: string; source: string } | null = null;
  await page.route('**/api/v1/reactions', async (route) => {
    sent = route.request().postDataJSON();
    state.cards = state.cards.filter((item) => item.player.player_id !== sent?.target_id);
    await route.fulfill({ json: { outcome: 'liked' } });
  });

  await page.goto('/likes');
  await expect(page.getByRole('heading', { name: 'Priya, 31' })).toBeVisible();
  await page.getByRole('button', { name: 'Like' }).click();
  await expect(page.locator('.toaster').getByText('Like saved.')).toBeVisible();
  await expect(page.getByRole('dialog')).not.toBeVisible();
  await expect(page.getByRole('heading', { name: 'Nadia, 31' })).toBeVisible();
  await expect(page.locator('.sidebar-nav a[href="/likes"] .nav-count')).toHaveText('1');
  expect(sent).toEqual({ target_id: firstID, action: 'like', source: 'likes' });
});

test('Likes you confirmed match shows green scene and updates shared navigation', async ({ page }) => {
  await mockSignedIn(page);
  const state = {
    cards: [
      card('11111111-1111-4111-8111-111111111111', 'Priya'),
      card('33333333-3333-4333-8333-333333333333', 'Nadia')
    ]
  };
  await mockQueue(page, state);
  await page.route('**/api/v1/reactions', async (route) => {
    const body = route.request().postDataJSON();
    state.cards = state.cards.filter((item) => item.player.player_id !== body.target_id);
    await route.fulfill({
      json: { outcome: 'matched', match_id: '22222222-2222-4222-8222-222222222222' }
    });
  });

  await page.goto('/likes');
  await page.getByRole('button', { name: 'Like' }).click();
  const scene = page.getByRole('dialog');
  await expect(scene.getByRole('heading', { name: 'Match!' })).toBeVisible();
  await expect(scene).toHaveAttribute('data-tone', 'like');
  await expect(scene).toBeHidden({ timeout: 8000 });
  await expect(page).toHaveURL(/\/likes$/);
  await expect(page.getByRole('heading', { name: 'Nadia, 31' })).toBeFocused();
  await expect(page.locator('.sidebar-nav a[href="/likes"] .nav-count')).toHaveText('1');
  await expect(page.getByRole('link', { name: 'Matches, new match' }).first()).toBeVisible();
});

test('Likes you stale 409 reloads the queue without a success scene', async ({ page }) => {
  await mockSignedIn(page);
  const state = {
    cards: [
      card('11111111-1111-4111-8111-111111111111', 'Priya'),
      card('33333333-3333-4333-8333-333333333333', 'Nadia')
    ]
  };
  const loads = await mockQueue(page, state);
  await page.route('**/api/v1/reactions', async (route) => {
    const body = route.request().postDataJSON();
    state.cards = state.cards.filter((item) => item.player.player_id !== body.target_id);
    await route.fulfill({ status: 409, json: { error: 'That reaction was already recorded.' } });
  });

  await page.goto('/likes');
  await expect(page.getByRole('heading', { name: 'Priya, 31' })).toBeVisible();
  await page.getByRole('button', { name: 'Like' }).click();
  await expect(page.getByRole('alert')).toContainText('That reaction was already recorded.');
  await expect(page.getByRole('heading', { name: 'Nadia, 31' })).toBeVisible();
  await expect(page.getByRole('dialog')).not.toBeVisible();
  await expect(page.locator('.sidebar-nav a[href="/likes"] .nav-count')).toHaveText('1');
  expect(loads()).toBeGreaterThanOrEqual(2);
});

test('Likes you Safety opens the real report/block dialog and updates shared state only after action', async ({
  page
}) => {
  await mockSignedIn(page);
  const priyaID = '11111111-1111-4111-8111-111111111111';
  const state = {
    cards: [
      card(priyaID, 'Priya'),
      card('33333333-3333-4333-8333-333333333333', 'Nadia')
    ]
  };
  await mockQueue(page, state);
  let blocks = 0;
  let reactions = 0;
  await page.route('**/api/v1/reactions', (route) => {
    reactions += 1;
    return route.abort();
  });
  await page.route('**/api/v1/blocks', async (route) => {
    blocks += 1;
    expect(route.request().postDataJSON()).toEqual({ target_id: priyaID });
    state.cards = state.cards.filter((item) => item.player.player_id !== priyaID);
    await route.fulfill({ status: 204, body: '' });
  });

  await page.goto('/likes');
  await expect(page.getByRole('heading', { name: 'Priya, 31' })).toBeVisible();
  await expect(page.locator('.sidebar-nav a[href="/likes"] .nav-count')).toHaveText('2');
  await page.getByRole('button', { name: 'Safety options for Priya' }).click();
  await expect(page.getByRole('heading', { name: 'Report Priya' })).toBeVisible();
  expect(blocks).toBe(0);
  await page.getByRole('button', { name: 'Block instead' }).click();
  await expect(page.getByRole('heading', { name: 'Block Priya?' })).toBeVisible();
  expect(blocks).toBe(0);
  await page.getByRole('button', { name: 'Block', exact: true }).click();
  await expect(page.getByRole('dialog')).not.toBeVisible();
  await expect(page.getByRole('heading', { name: 'Nadia, 31' })).toBeFocused();
  await expect(page.locator('.sidebar-nav a[href="/likes"] .nav-count')).toHaveText('1');
  expect(blocks).toBe(1);
  expect(reactions).toBe(0);
});
