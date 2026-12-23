import { describe, expect, it } from 'vitest';
import type { LogEntry } from './api';
import { mergeEntries } from './console.svelte';

const START = Date.parse('2026-01-01T00:00:00Z');

/** An entry whose timestamp follows its id, unless told otherwise. */
function entry(id: number, second = id, line = `line ${id}`): LogEntry {
  return {
    id,
    timestamp: new Date(START + second * 1_000).toISOString(),
    source: 'stdout',
    origin: '',
    line,
  };
}

const ids = (entries: readonly LogEntry[]): number[] => entries.map((item) => item.id);
const range = (from: number, to: number): LogEntry[] =>
  Array.from({ length: to - from + 1 }, (_, index) => entry(from + index));

describe('mergeEntries', () => {
  it('appends newer entries in order', () => {
    expect(ids(mergeEntries([], range(1, 2)))).toEqual([1, 2]);
    expect(ids(mergeEntries(range(1, 2), range(3, 4)))).toEqual([1, 2, 3, 4]);
  });

  it('inserts older entries at their place', () => {
    const buffer = [entry(2), entry(5), entry(9)];
    expect(ids(mergeEntries(buffer, [entry(7), entry(1), entry(3)]))).toEqual([1, 2, 3, 5, 7, 9]);
  });

  it('ignores duplicates, keeping the buffered entry', () => {
    const merged = mergeEntries(range(1, 3), [entry(3, 3, 'again'), entry(1, 1, 'again')]);
    expect(ids(merged)).toEqual([1, 2, 3]);
    expect(merged.map((item) => item.line)).toEqual(['line 1', 'line 2', 'line 3']);
  });

  it('drops the buffer when the manager restarted its numbering', () => {
    expect(ids(mergeEntries(range(1, 5), [entry(1, 100)]))).toEqual([1]);
    expect(ids(mergeEntries(range(1, 5), [entry(5, 100)]))).toEqual([5]);
    expect(ids(mergeEntries(range(1, 5), [entry(1, 100), entry(2, 101)]))).toEqual([1, 2]);
  });

  it('does not modify its arguments', () => {
    const buffer = [entry(2)];
    const incoming = [entry(1), entry(3)];
    mergeEntries(buffer, incoming);
    expect(ids(buffer)).toEqual([2]);
    expect(ids(incoming)).toEqual([1, 3]);
  });

  it('keeps only the newest 2000 entries', () => {
    const merged = mergeEntries(range(1, 2_000), range(2_001, 2_005));
    expect(merged).toHaveLength(2_000);
    expect(merged[0]?.id).toBe(6);
    expect(merged.at(-1)?.id).toBe(2_005);
  });
});
