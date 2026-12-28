import { describe, expect, it } from 'vitest';
import { distanceLabel, nextAvailabilityLabel, reportCategories, weekdayLabel, weekdayName } from './api';

describe('distanceLabel', () => {
  it('uses the under-one-mile copy for zero', () => {
    expect(distanceLabel(0)).toBe('Under 1 mile');
  });

  it('uses singular and plural whole miles', () => {
    expect(distanceLabel(1)).toBe('1 mile');
    expect(distanceLabel(3)).toBe('3 miles');
  });
});

describe('weekdayLabel', () => {
  it('uses ISO weekday numbering', () => {
    expect(weekdayLabel(1)).toBe('Mon');
    expect(weekdayLabel(7)).toBe('Sun');
  });

  it('provides full weekday names for text lists', () => {
    expect(weekdayName(1)).toBe('Monday');
    expect(weekdayName(2)).toBe('Tuesday');
    expect(weekdayName(7)).toBe('Sunday');
  });
});

describe('nextAvailabilityLabel', () => {
  it('labels today, tomorrow and later weekday windows in London', () => {
    const now = new Date('2026-12-28T10:00:00Z');
    expect(nextAvailabilityLabel({ weekday: 1, start: '18:00', end: '20:00', date: '2026-12-28' }, now)).toBe('Today · 18:00–20:00');
    expect(nextAvailabilityLabel({ weekday: 2, start: '19:00', end: '20:00', date: '2026-12-29' }, now)).toBe('Tomorrow · 19:00–20:00');
    expect(nextAvailabilityLabel({ weekday: 4, start: '09:00', end: '11:00', date: '2026-12-31' }, now)).toBe('Thu · 09:00–11:00');
    expect(nextAvailabilityLabel(undefined, now)).toBe('No shared play window yet');
  });
});

describe('report categories', () => {
  it('matches the backend enum', () => {
    expect(reportCategories.map(([value]) => value)).toEqual([
      'fake_profile',
      'harassment',
      'contact_details',
      'underage',
      'other'
    ]);
  });
});
