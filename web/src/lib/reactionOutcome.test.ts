import { describe, expect, it } from 'vitest';
import { reactionPresentation } from './reactionOutcome';

describe('production reaction presentations', () => {
  it('maps only confirmed special outcomes', () => {
    expect(reactionPresentation('matched', 'discover')).toEqual({ tone: 'like', title: 'Match!' });
    expect(reactionPresentation('matched', 'likes')).toEqual({ tone: 'like', title: 'Match!' });
    expect(reactionPresentation('missed_like', 'discover')).toEqual({ tone: 'pass', title: 'Missed match' });
    expect(reactionPresentation('passed', 'likes')).toEqual({ tone: 'pass', title: 'Passed' });
  });

  it('does not animate ordinary outcomes', () => {
    expect(reactionPresentation('liked', 'discover')).toBeNull();
    expect(reactionPresentation('passed', 'discover')).toBeNull();
    expect(reactionPresentation('liked', 'likes')).toBeNull();
  });
});
