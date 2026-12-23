import { describe, expect, it } from 'vitest';
import {
  formatBytes,
  formatCurrency,
  formatCurrencyCompact,
  formatDateTime,
  formatDuration,
  formatLatency,
  formatRelative,
  formatVersion,
  utf8Length,
  webUrl,
} from './format';

describe('formatBytes', () => {
  it.each([
    [0, '0 B'],
    [-5, '0 B'],
    [Number.NaN, '0 B'],
    [Number.POSITIVE_INFINITY, '0 B'],
    [1, '1 B'],
    [1023, '1023 B'],
    [1024, '1.0 KiB'],
    [1536, '1.5 KiB'],
    [100 * 1024, '100 KiB'],
    [5 * 1024 ** 2, '5.0 MiB'],
    [2 * 1024 ** 3, '2.0 GiB'],
    [3000 * 1024 ** 4, '3000 TiB'],
  ])('formats %d as %s', (bytes, expected) => {
    expect(formatBytes(bytes)).toBe(expected);
  });
});

describe('formatCurrency', () => {
  it.each([
    [0, '£0'],
    [1_250_000, '£1,250,000'],
    [-45_000, '-£45,000'],
    [1234.6, '£1,235'],
    [-0.4, '£0'],
  ])('formats %d as %s', (amount, expected) => {
    expect(formatCurrency(amount)).toBe(expected);
  });
});

describe('formatCurrencyCompact', () => {
  it.each([
    [0, '£0'],
    [999, '£999'],
    [1_000, '£1k'],
    [1_200, '£1.2k'],
    [450_000, '£450k'],
    [999_949, '£1000k'],
    [999_950, '£1M'],
    [1_200_000, '£1.2M'],
    [2_500_000_000, '£2.5B'],
    [3_000_000_000_000, '£3T'],
    [5_000_000_000_000_000, '£5000T'],
    [-1_200_000, '-£1.2M'],
    [-999_950, '-£1M'],
    [-0.2, '£0'],
  ])('formats %d as %s', (amount, expected) => {
    expect(formatCurrencyCompact(amount)).toBe(expected);
  });
});

describe('formatDuration', () => {
  it.each([
    [-10, '0s'],
    [0, '0s'],
    [59.9, '59s'],
    [60, '1m 0s'],
    [3_599, '59m 59s'],
    [3_600, '1h 0m'],
    [86_399, '23h 59m'],
    [90_061, '1d 1h 1m'],
  ])('formats %d seconds as %s', (seconds, expected) => {
    expect(formatDuration(seconds)).toBe(expected);
  });
});

describe('formatLatency', () => {
  it.each([
    [0, '<1 ms'],
    [0.9, '<1 ms'],
    [1, '1.0 ms'],
    [9.44, '9.4 ms'],
    [10, '10 ms'],
    [123.6, '124 ms'],
  ])('formats %d as %s', (ms, expected) => {
    expect(formatLatency(ms)).toBe(expected);
  });
});

describe('formatVersion', () => {
  it('prefixes numeric versions only', () => {
    expect(formatVersion('1.2.3')).toBe('v1.2.3');
    expect(formatVersion('dev')).toBe('dev');
    expect(formatVersion('v2')).toBe('v2');
    expect(formatVersion('')).toBe('');
  });
});

describe('formatRelative', () => {
  const now = Date.parse('2026-06-15T12:00:00Z');
  const ago = (seconds: number): string => new Date(now - seconds * 1_000).toISOString();

  it.each([
    [-60, 'just now'],
    [0, 'just now'],
    [44, 'just now'],
    [45, '1m ago'],
    [3_599, '59m ago'],
    [3_600, '1h ago'],
    [86_399, '23h ago'],
  ])('formats %d seconds ago as %s', (seconds, expected) => {
    expect(formatRelative(ago(seconds), now)).toBe(expected);
  });

  it('gives the date after a day', () => {
    expect(formatRelative(ago(86_400), now)).toBe(formatDateTime(ago(86_400)));
  });

  it('returns unreadable values unchanged', () => {
    expect(formatRelative('never', now)).toBe('never');
  });
});

describe('webUrl', () => {
  it('keeps web links', () => {
    for (const url of ['http://example.com', 'https://example.com/a?b=c', 'HTTPS://EXAMPLE.COM']) {
      expect(webUrl(url)).toBe(url);
    }
  });

  it.each([
    'javascript:alert(1)',
    ' javascript:alert(1)',
    'data:text/html,hi',
    'ftp://example.com',
    '//example.com',
    '/relative',
    'example.com',
    '',
    undefined,
  ])('blocks %s', (url) => {
    expect(webUrl(url)).toBeUndefined();
  });
});

describe('utf8Length', () => {
  it('counts bytes rather than characters', () => {
    expect(utf8Length('')).toBe(0);
    expect(utf8Length('abc')).toBe(3);
    expect(utf8Length('é')).toBe(2);
    expect(utf8Length('€')).toBe(3);
    expect(utf8Length('🚂')).toBe(4);
  });
});
