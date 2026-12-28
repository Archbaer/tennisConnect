import { apiJSON } from './api';

export type AvatarOption = { id: string; url: string; label: string };
export type RacquetOption = { id: string; brand: string; model: string; icon_url: string };
export type RacquetSelection = { racquet_id: string; preferred: boolean };

export async function loadIdentityCatalogues(): Promise<{ avatars: AvatarOption[]; racquets: RacquetOption[] }> {
  const [avatarBody, racquetBody] = await Promise.all([
    apiJSON<{ avatars: AvatarOption[] }>('/api/v1/avatars'),
    apiJSON<{ racquets: RacquetOption[] }>('/api/v1/racquets')
  ]);
  return { avatars: avatarBody.avatars, racquets: racquetBody.racquets };
}

export function validSelections(selections: RacquetSelection[]): boolean {
  if (selections.length > 3) return false;
  if (new Set(selections.map((item) => item.racquet_id)).size !== selections.length) return false;
  return selections.filter((item) => item.preferred).length <= 1;
}
