import { expect, test, type BrowserContext } from '@playwright/test';

import { tokens } from './auth';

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

test('legacy profile-photo API routes return API 404, never SPA HTML or image bytes', async ({
  context
}) => {
  await useSession(context);
  const id = '11111111-1111-4111-8111-111111111111';
  const routes = [
    { method: 'GET', path: '/api/v1/photos' },
    { method: 'POST', path: '/api/v1/photos' },
    { method: 'GET', path: `/api/v1/photos/${id}/url` },
    { method: 'POST', path: `/api/v1/photos/${id}/process` },
    { method: 'DELETE', path: `/api/v1/photos/${id}` }
  ] as const;

  for (const route of routes) {
    const response = await context.request.fetch(route.path, { method: route.method });
    expect(response.status(), `${route.method} ${route.path}`).toBe(404);
    const body = await response.text();
    expect(body.toLowerCase()).not.toContain('<html');
    expect(body.toLowerCase()).not.toContain('<!doctype');
    expect(body.charCodeAt(0)).not.toBe(0xff);
  }
});
