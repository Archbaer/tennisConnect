import type { Page } from '@playwright/test';

export const identityFields = {
  avatar_id: 'portrait-01',
  avatar_url: '/avatars/portrait-01.svg',
  avatar_label: 'Green court portrait',
  racquets: [
    {
      id: 'wilson-blade-98',
      brand: 'Wilson',
      model: 'Blade 98',
      icon_url: '/racquets/wilson-blade-98.svg',
      preferred: true
    },
    {
      id: 'babolat-pure-drive',
      brand: 'Babolat',
      model: 'Pure Drive',
      icon_url: '/racquets/babolat-pure-drive.svg',
      preferred: false
    }
  ]
};

export const cardFields = {
  ...identityFields,
  shared_availability: [{ weekday: 2 as const, period: 'evening' as const }],
  availability: [{ weekday: 2 as const, period: 'evening' as const }],
  next_availability: { weekday: 2, start: '18:00', end: '20:00', date: '2026-12-29' },
  reliability_played: 4,
  reliability_no_shows: 0
};

export const matchFields = {
  avatar_id: identityFields.avatar_id,
  avatar_url: identityFields.avatar_url,
  avatar_label: identityFields.avatar_label,
  racquets: identityFields.racquets
};

export function queueCard(id: string, name: string, age = 31) {
  return {
    player: {
      player_id: id,
      display_name: name,
      age,
      gender: 'woman' as const,
      skill_level: 'intermediate',
      bio: 'Ready to play.',
      play_summary: 'Tuesday evenings',
      ...cardFields,
      distance_miles: 3
    }
  };
}

export async function mockSignedIn(page: Page) {
  await page.route('**/api/v1/auth/session', (route) => route.fulfill({ status: 204, body: '' }));
  await page.route('**/api/v1/account/safety-notice', (route) =>
    route.fulfill({ json: { watchlisted: false, strikes: 0 } })
  );
  await page.route('**/api/v1/likes/incoming?**', (route) =>
    route.fulfill({ json: { cards: [], next_cursor: null, pending_count: 0 } })
  );
}
