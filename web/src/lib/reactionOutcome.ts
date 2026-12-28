import type { ReactionOutcome } from './api';

export type ReactionPresentation = { tone: 'like' | 'pass'; title: string };

export function reactionPresentation(outcome: ReactionOutcome, source: 'discover' | 'likes'): ReactionPresentation | null {
  if (outcome === 'matched') return { tone: 'like', title: 'Match!' };
  if (outcome === 'missed_like') return { tone: 'pass', title: 'Missed match' };
  if (source === 'likes' && outcome === 'passed') return { tone: 'pass', title: 'Passed' };
  return null;
}
