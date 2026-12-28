import { randomBytes } from 'node:crypto';
import { writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { resetDatabase } from './database';

const statePath = fileURLToPath(new URL('./.auth.json', import.meta.url));

function tokenPair() {
  return randomBytes(32).toString('base64url');
}

export default function seed(): void {
  const state = {
    player: tokenPair(),
    banned: tokenPair(),
    reviewer: tokenPair(),
    opponent: tokenPair(),
    opponent2: tokenPair(),
    player2: tokenPair()
  };

  writeFileSync(statePath, JSON.stringify(state), { mode: 0o600 });
  resetDatabase();
}
