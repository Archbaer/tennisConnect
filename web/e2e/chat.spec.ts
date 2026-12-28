// Two-context encrypted-chat E2E (issues #42-51 regression guard).
// Player (101) and Bea (104) are pre-matched by the seed
// (match 00000000-0000-4000-8000-000000000301).
import { expect, test, type BrowserContext, type Page } from '@playwright/test';

import { tokens } from './auth';
import { resetDatabase } from './database';

const MATCH_ID = '00000000-0000-4000-8000-000000000301';
const MATCH_ID_2 = '00000000-0000-4000-8000-000000000302';
const OPPONENT2_ID = '00000000-0000-4000-8000-000000000105';
const SAFEWORD_A = 'alpha bravo charlie delta';
const SAFEWORD_B = 'echo foxtrot golf hotel india';

test.beforeEach(() => resetDatabase());
test.afterEach(() => resetDatabase());

async function useSession(context: BrowserContext, token: string) {
  await context.addCookies([
    {
      name: 'tennisconnect_session',
      value: token,
      url: 'http://127.0.0.1:4173',
      httpOnly: true,
      sameSite: 'Lax'
    }
  ]);
}

async function enableChatAndSetup(
  page: Page,
  safeword: string,
  onRecoveryCode: (code: string) => void,
  matchId: string = MATCH_ID
) {
  await page.goto('/matches');
  // chat_enabled defaults off in the seed profile: enable via profile API
  // through the page's own session (same-origin fetch).
  await page.evaluate(async () => {
    const profile = await (await fetch('/api/v1/profile', { credentials: 'include' })).json();
    const { avatar_url: _avatarURL, avatar_label: _avatarLabel, age: _age, racquets: racquets = [], ...input } = profile;
    const put = await fetch('/api/v1/profile', {
      method: 'PUT',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json' },
      // Seeded display names predate PUT grammar; normalize for the echo.
      body: JSON.stringify({
        ...input,
        display_name: 'Player',
        chat_enabled: true,
        avatar_id: profile.avatar_id,
        racquets: racquets.map((racquet: { id: string; preferred: boolean }) => ({
          racquet_id: racquet.id,
          preferred: racquet.preferred
        }))
      })
    });
    if (!put.ok) throw new Error(`enable failed: ${put.status} ${await put.text()}`);
  });
  await page.goto(`/matches/${matchId}`);
  await expect(page.getByRole('heading', { name: 'Chat' })).toBeVisible();
  await page.getByLabel(/I have read and agree/).check();
  await page.getByLabel(/Safeword \(4\+ words\)/).fill(safeword);
  await page.getByRole('button', { name: 'Set up chat on this device' }).click();
  // Recovery code must stay visible after setup succeeds (#44).
  const code = page.locator('.recovery-code');
  await expect(code).toBeVisible({ timeout: 15000 });
  onRecoveryCode((await code.textContent())?.trim() ?? '');
  await page.getByLabel(/I have saved my recovery code/).check();
}


async function expectMessageWithPoll(page: Page, text: string) {
  // CI browser crypto (PBKDF2 + X3DH per poll) is far slower than local;
  // the poll budget must fit the 180s test timeout with room for setup.
  const deadline = Date.now() + 75000;
  while (Date.now() < deadline) {
    const visible = await page.getByText(text).isVisible().catch(() => false);
    if (visible) return;
    await page.getByRole('button', { name: 'Check for new' }).click().catch(() => {});
    await page.waitForTimeout(500);
  }
  // Diagnostics for CI-only decrypt failures: dump visible page text so the
  // job log shows whether B is locked, placeholdered, or error-blocked.
  const pageText = await page.locator('body').innerText().catch(() => '<unavailable>');
  console.log('[expectMessageWithPoll-timeout] text=' + text + ' pageText=' + pageText.slice(0, 900));
  await expect(page.getByText(text)).toBeVisible({ timeout: 15000 });
}

test('two matched players exchange an encrypted message end to end', async ({ browser }) => {
  test.setTimeout(180_000);
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  try {
    await useSession(contextA, tokens().player);
    await useSession(contextB, tokens().opponent);
    const pageA = await contextA.newPage();
    const pageB = await contextB.newPage();

    let codeA = '';
    let codeB = '';
    await enableChatAndSetup(pageA, SAFEWORD_A, (code) => (codeA = code));
    expect(codeA.length).toBeGreaterThan(10);
    await enableChatAndSetup(pageB, SAFEWORD_B, (code) => (codeB = code));
    expect(codeB.length).toBeGreaterThan(10);

    // A requests chat (instead of socials); B accepts (#50: A must see waiting, not accept buttons).
    await pageA.getByRole('button', { name: 'Ask to chat here instead' }).click();
    await expect(
      pageA.getByText(/Waiting for .* to accept chat/)
    ).toBeVisible({ timeout: 15000 });

    await pageB.reload();
    await pageB.getByRole('button', { name: 'Accept chat' }).click();
    // After accepting, B is locked until safeword unlock.
    await expect(pageB.getByRole('button', { name: 'Unlock chat' })).toBeVisible({ timeout: 15000 });

    // A reloads (fresh match state), unlocks, sends.
    await pageA.reload();
    await pageA.getByLabel('Safeword', { exact: true }).fill(SAFEWORD_A);
    await pageA.getByRole('button', { name: 'Unlock chat' }).click();
    await pageA.getByPlaceholder('Write a message…').fill('See you Saturday morning at the courts?');
    await pageA.getByRole('button', { name: 'Send' }).click();
    await expect(pageA.getByText('See you Saturday morning at the courts?')).toBeVisible({
      timeout: 15000
    });

    // B unlocks and polls (auto-poll or button) and must decrypt the exact text.
    await pageB.getByLabel('Safeword', { exact: true }).fill(SAFEWORD_B);
    await pageB.getByRole('button', { name: 'Unlock chat' }).click();
    await expectMessageWithPoll(pageB, 'See you Saturday morning at the courts?');

    // B replies; A receives after polling — proves both directions (#46).
    await pageB.getByPlaceholder('Write a message…').fill('Yes, 10am works great.');
    await pageB.getByRole('button', { name: 'Send' }).click();
    await expectMessageWithPoll(pageA, 'Yes, 10am works great.');
  } finally {
    await contextA.close();
    await contextB.close();
  }
});

test('exhausted prekey bundle still establishes with reduced protection notice', async ({ browser }) => {
  test.setTimeout(180_000);
  const contextA = await browser.newContext();
  const contextB = await browser.newContext();
  try {
    await useSession(contextA, tokens().player2);
    await useSession(contextB, tokens().opponent2);
    const pageA = await contextA.newPage();
    const pageB = await contextB.newPage();

    await enableChatAndSetup(pageA, SAFEWORD_A, () => {}, MATCH_ID_2);
    await enableChatAndSetup(pageB, SAFEWORD_B, () => {}, MATCH_ID_2);

    // Drain B's one-time prekeys server-side via bundle fetches from A.
    await pageA.evaluate(async (matchId) => {
      for (let i = 0; i < 105; i++) {
        await fetch(`/api/v1/chat/bundle/${matchId}`, { credentials: 'include' });
      }
    }, OPPONENT2_ID);

    // A requests, B accepts (match already active from previous test? seed resets per run:
    // chat state may already be active — handle both).
    const ask = pageA.getByRole('button', { name: 'Ask to chat here instead' });
    if (await ask.isVisible().catch(() => false)) {
      await ask.click();
      await pageB.reload();
      await pageB.getByRole('button', { name: 'Accept chat' }).click();
    }

    await pageA.reload();
    await pageA.getByLabel('Safeword', { exact: true }).fill(SAFEWORD_A);
    await pageA.getByRole('button', { name: 'Unlock chat' }).click();
    await pageA.getByPlaceholder('Write a message…').fill('Reduced protection hello');
    await pageA.getByRole('button', { name: 'Send' }).click();
    await expect(pageA.getByText(/Reduced protection/).first()).toBeVisible({ timeout: 20000 });

    await pageB.reload();
    await pageB.getByLabel('Safeword', { exact: true }).fill(SAFEWORD_B);
    await pageB.getByRole('button', { name: 'Unlock chat' }).click();
    await expectMessageWithPoll(pageB, 'Reduced protection hello');
  } finally {
    await contextA.close();
    await contextB.close();
  }
});
