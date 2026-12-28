import { writable } from 'svelte/store';
import { apiJSON } from './api';

export const pendingLikes = writable(0);

export async function refreshPendingLikes(): Promise<number> {
  try {
    const page = await apiJSON<{ pending_count: number }>('/api/v1/likes/incoming?limit=20');
    pendingLikes.set(page.pending_count);
    return page.pending_count;
  } catch {
    return 0;
  }
}
