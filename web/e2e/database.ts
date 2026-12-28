import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { tokens } from './auth';

const seedPath = fileURLToPath(new URL('./seed.sql', import.meta.url));
const databaseURL =
  process.env.TEST_DATABASE_URL ??
  'postgres://tennisconnect:local-development-only@localhost:5432/tennisconnect_test?sslmode=disable';

function hash(token: string): string {
  return createHash('sha256').update(token).digest('hex');
}

// Re-applies the fixed fixture with the current run's session tokens. Real-API
// specs call this so each project/test starts from the same server state.
export function resetDatabase(): void {
  const current = tokens();
  const sql = readFileSync(seedPath, 'utf8')
    .replaceAll('{{PLAYER_HASH}}', hash(current.player))
    .replaceAll('{{BANNED_HASH}}', hash(current.banned))
    .replaceAll('{{REVIEWER_HASH}}', hash(current.reviewer))
    .replaceAll('{{OPPONENT_HASH}}', hash(current.opponent))
    .replaceAll('{{OPPONENT2_HASH}}', hash(current.opponent2))
    .replaceAll('{{PLAYER2_HASH}}', hash(current.player2));

  try {
    execFileSync('psql', [databaseURL, '-v', 'ON_ERROR_STOP=1', '-f', '-'], {
      input: sql,
      stdio: ['pipe', 'ignore', 'inherit']
    });
    return;
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== 'ENOENT') {
      throw error;
    }
  }

  // Local development often has Docker but no host psql client.
  execFileSync(
    'docker',
    [
      'compose',
      'exec',
      '-T',
      'database',
      'psql',
      '--username=tennisconnect',
      '--dbname=tennisconnect_test',
      '-v',
      'ON_ERROR_STOP=1',
      '-f',
      '-'
    ],
    { input: sql, stdio: ['pipe', 'ignore', 'inherit'], cwd: '..' }
  );
}
