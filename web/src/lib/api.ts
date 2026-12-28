export class ApiError extends Error {
  status: number;

  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

const apiBase = import.meta.env.PUBLIC_API_BASE_URL ?? '';

export async function api(path: string, init: RequestInit = {}): Promise<Response> {
  if (typeof navigator !== 'undefined' && !navigator.onLine) {
    throw new ApiError(0, 'You are offline. Reconnect and try again.');
  }
  let response: Response;
  try {
    // Only default to JSON for string bodies: FormData must keep its
    // browser-generated multipart boundary (#65 evidence uploads).
    const isFormData = typeof FormData !== 'undefined' && init.body instanceof FormData;
    response = await fetch(`${apiBase}${path}`, {
      ...init,
      credentials: 'include',
      headers: {
        ...(init.body && !isFormData ? { 'Content-Type': 'application/json' } : {}),
        ...init.headers
      }
    });
  } catch (problem) {
    if (problem instanceof TypeError) {
      throw new ApiError(0, 'You appear to be offline. Reconnect and try again.');
    }
    throw problem;
  }
  if (!response.ok) {
    let message = 'Something went wrong.';
    try {
      const body = await response.json();
      message = body.error ?? message;
    } catch {
      // Keep the generic message for non-JSON failures.
    }
    throw new ApiError(response.status, message);
  }
  return response;
}

export async function apiJSON<T>(path: string, init: RequestInit = {}): Promise<T> {
  const response = await api(path, init);
  if (response.status === 204) {
    return undefined as T;
  }
  return (await response.json()) as T;
}

export type Availability = { weekday: number; start: string; end: string };

export type Profile = {
  avatar_id?: string;
  avatar_url?: string;
  avatar_label?: string;
  racquets?: RacquetSummary[];
  display_name: string;
  gender: 'woman' | 'man';
  skill_level: 'beginner' | 'improver' | 'intermediate' | 'advanced';
  ranking?: string | null;
  bio: string;
  gender_preference: 'women' | 'men' | 'all';
  min_age: number;
  max_age: number;
  skill_tolerance: 0 | 1;
  competitiveness?: string | null;
  format?: string | null;
  chat_enabled?: boolean;
  availability: Availability[];
  instagram_handle?: string | null;
  age?: number;
};

export type DiscoveryCard = {
  player: {
    player_id: string;
    display_name: string;
    age: number;
    gender: 'woman' | 'man';
    skill_level: string;
    bio: string;
    play_summary: string;
    avatar_id: string;
    avatar_url: string;
    avatar_label: string;
    racquets: RacquetSummary[];
    photo_urls?: string[];
    distance_miles: number;
    shared_availability: SlotLabel[];
    availability: SlotLabel[];
    next_availability?: NextAvailability;
    competitiveness?: string;
    format?: string;
    reliability_played?: number;
    reliability_no_shows?: number;
  };
};

export type NextAvailability = { weekday: number; start: string; end: string; date: string };
export type RacquetSummary = {
  id: string;
  brand: string;
  model: string;
  icon_url: string;
  preferred: boolean;
};

export function nextAvailabilityLabel(next: NextAvailability | null | undefined, now = new Date()): string {
  if (!next) return 'No shared play window yet';
  const londonToday = new Intl.DateTimeFormat('en-CA', { timeZone: 'Europe/London' }).format(now);
  const target = new Date(`${next.date}T12:00:00Z`);
  const today = new Date(`${londonToday}T12:00:00Z`);
  const days = Math.round((target.getTime() - today.getTime()) / 86_400_000);
  const day = days === 0 ? 'Today' : days === 1 ? 'Tomorrow' : weekdayLabel(next.weekday);
  return `${day} · ${next.start}–${next.end}`;
}

export type SlotLabel = {
  weekday: number;
  period: 'morning' | 'afternoon' | 'evening';
};

export type DiscoveryDetail = {
  player: Omit<DiscoveryCard['player'], 'availability'> & {
    // Detail keeps the exact windows; the list payload's coarse
    // availability labels are shadowed server-side on this endpoint.
    availability: Availability[];
  };
};

export type ReactionOutcome = 'liked' | 'matched' | 'passed' | 'missed_like';

export type Match = {
  match_id: string;
  player_id: string;
  display_name: string;
  matched_at: string;
  has_instagram: boolean;
  revealed: boolean;
  avatar_id?: string;
  avatar_url?: string;
  avatar_label?: string;
  racquets?: RacquetSummary[];
  photo_urls?: string[];
  chat_state?: 'none' | 'requested' | 'active' | 'declined';
  chat_requested_by?: string;
};

export type ChatIdentity = {
  user_id: string;
  encryption_public_key: string;
  signing_public_key: string;
  fingerprint: string;
};

export type ChatEnvelope = {
  id: string;
  match_id: string;
  sender_id: string;
  seq: number;
  client_ts: string;
  ciphertext_b64: string;
  nonce_b64: string;
  frank_sig_b64: string;
  created_at: string;
  header_dh_pub?: string;
  header_pn?: number;
  header_opk_id?: number;
  header_n?: number;
  eph_pub?: string;
};

export type Report = {
  report_id: string;
  target_id: string;
  display_name: string;
  category: string;
  details: string;
  status: string;
  created_at: string;
  review_due_at: string;
  overdue: boolean;
  reviewed_at?: string;
};

export const reportCategories = [
  ['fake_profile', 'Fake profile'],
  ['harassment', 'Harassment or abuse'],
  ['contact_details', 'Contact details in the profile'],
  ['underage', 'Looks like someone under 18'],
  ['other', 'Something else']
] as const;

export function distanceLabel(miles: number): string {
  return miles === 0 ? 'Under 1 mile' : `${miles} ${miles === 1 ? 'mile' : 'miles'}`;
}

const weekdayNames = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'];

export function weekdayLabel(day: number): string {
  return weekdayNames[day - 1]?.slice(0, 3) ?? '';
}

export function weekdayName(day: number): string {
  return weekdayNames[day - 1] ?? '';
}

export function formatDate(value: string): string {
  return new Intl.DateTimeFormat('en-GB', {
    dateStyle: 'medium',
    timeZone: 'Europe/London'
  }).format(new Date(value));
}

export function relativeDate(value: string): string {
  const seconds = Math.round((new Date(value).getTime() - Date.now()) / 1000);
  const formatter = new Intl.RelativeTimeFormat('en-GB', { numeric: 'auto' });
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ['day', 86400],
    ['hour', 3600],
    ['minute', 60]
  ];
  for (const [unit, size] of units) {
    if (Math.abs(seconds) >= size) return formatter.format(Math.round(seconds / size), unit);
  }
  return 'just now';
}
