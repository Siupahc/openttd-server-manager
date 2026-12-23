import { describe, expect, it } from 'vitest';
import { formatGameDate, gameDay, niceTicks, spread } from './chart';

describe('formatGameDate', () => {
  it('formats with and without the day', () => {
    expect(formatGameDate('1950-03-05')).toBe('5 Mar 1950');
    expect(formatGameDate('1950-12-31', false)).toBe('Dec 1950');
    expect(formatGameDate('50000-01-01')).toBe('1 Jan 50000');
  });

  it('returns what it cannot read unchanged', () => {
    expect(formatGameDate('')).toBe('');
    expect(formatGameDate('1950-13-01')).toBe('1950-13-01');
  });
});

describe('gameDay', () => {
  const between = (from: string, to: string): number => gameDay(to) - gameDay(from);

  it('counts consecutive days across months and years', () => {
    expect(between('1950-01-31', '1950-02-01')).toBe(1);
    expect(between('1950-12-31', '1951-01-01')).toBe(1);
    expect(between('1950-01-01', '1951-01-01')).toBe(365);
  });

  it('follows the leap year rules', () => {
    expect(between('1996-02-28', '1996-03-01')).toBe(2);
    expect(between('1997-02-28', '1997-03-01')).toBe(1);
    expect(between('1900-02-28', '1900-03-01')).toBe(1);
    expect(between('2000-02-28', '2000-03-01')).toBe(2);
  });

  it('handles years far beyond the present', () => {
    expect(between('2500-02-28', '2500-03-01')).toBe(1);
    expect(between('50000-02-28', '50000-03-01')).toBe(2);
    expect(between('5000000-12-31', '5000001-01-01')).toBe(1);
  });

  it('spans 146097 days every 400 years', () => {
    expect(between('1600-01-01', '2000-01-01')).toBe(146_097);
  });
});

describe('niceTicks', () => {
  it('covers positive values from zero', () => {
    expect(niceTicks([3, 97])).toEqual([0, 25, 50, 75, 100]);
  });

  it('covers negative and mixed values', () => {
    expect(niceTicks([-97, -3])).toEqual([-100, -75, -50, -25, 0]);
    expect(niceTicks([-40, 60])).toEqual([-50, -25, 0, 25, 50, 75]);
  });

  it('gives a usable scale without any range', () => {
    expect(niceTicks([])).toEqual([0, 1, 2, 3, 4]);
    expect(niceTicks([0, 0])).toEqual([0, 1, 2, 3, 4]);
  });

  it('handles constant values', () => {
    expect(niceTicks([1_000, 1_000])).toEqual([0, 250, 500, 750, 1000]);
    expect(niceTicks([-8, -8])).toEqual([-8, -6, -4, -2, 0]);
  });

  it('only uses whole steps', () => {
    expect(niceTicks([1])).toEqual([0, 1]);
    expect(niceTicks([9]).every(Number.isInteger)).toBe(true);
  });
});

describe('spread', () => {
  it('leaves positions that are far enough apart', () => {
    expect(spread([10, 50, 90], 10, 0, 100)).toEqual([10, 50, 90]);
  });

  it('pushes overlapping labels apart, keeping the input order', () => {
    expect(spread([52, 50, 51], 10, 0, 100)).toEqual([70, 50, 60]);
  });

  it('stays within the bounds', () => {
    expect(spread([99, 100, 100], 10, 0, 100)).toEqual([80, 90, 100]);
    expect(spread([-5, -5], 10, 0, 100)).toEqual([0, 10]);
  });

  it('does not modify its input', () => {
    const positions = [50, 50];
    spread(positions, 10, 0, 100);
    expect(positions).toEqual([50, 50]);
  });
});
