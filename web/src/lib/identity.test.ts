import { describe, expect, it } from 'vitest';
import { validSelections } from './identity';

describe('racquet selections', () => {
  it('accepts up to three unique racquets with at most one preferred', () => {
    expect(validSelections([{ racquet_id: 'a', preferred: true }, { racquet_id: 'b', preferred: false }])).toBe(true);
  });

  it('rejects excess, duplicate and multiply-preferred selections', () => {
    expect(validSelections(['a', 'b', 'c', 'd'].map((racquet_id) => ({ racquet_id, preferred: false })))).toBe(false);
    expect(validSelections([{ racquet_id: 'a', preferred: false }, { racquet_id: 'a', preferred: false }])).toBe(false);
    expect(validSelections([{ racquet_id: 'a', preferred: true }, { racquet_id: 'b', preferred: true }])).toBe(false);
  });
});
