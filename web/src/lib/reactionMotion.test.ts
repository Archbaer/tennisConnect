import { describe, expect, it } from 'vitest';
import { sampleFlight } from './reactionMotion';

describe('sampleFlight', () => {
  it.each(['like', 'pass'] as const)('%s trajectory is monotonic and reaches its final offset', (tone) => {
    const frames = sampleFlight(tone);
    const offsets = frames.map((frame) => Number(frame.offset));
    expect(offsets[0]).toBe(0);
    expect(offsets.at(-1)).toBe(1);
    expect(offsets.every((value, index) => index === 0 || value > offsets[index - 1])).toBe(true);
    expect(frames.some((frame) => String(frame.transform).includes('translate'))).toBe(true);
  });
});
