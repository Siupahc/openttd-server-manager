import { afterEach, describe, expect, it, vi } from 'vitest';
import cs from '../locales/cs';
import { formatDuration, formatNumber } from './format';
import { i18n, isLocale, LOCALES, msg, rich, t, tn } from './i18n.svelte';

afterEach(() => i18n.set('en'));

describe('t', () => {
  it('returns the source text in English', () => {
    i18n.set('en');
    expect(t('Save changes')).toBe('Save changes');
    expect(t('Signed in as {name}', { name: 'ada' })).toBe('Signed in as ada');
  });

  it('looks the text up in the dictionary of the language', () => {
    i18n.set('cs');
    expect(t('Appearance')).toBe(cs['Appearance']);
    expect(t('Appearance')).not.toBe('Appearance');
  });

  it('leaves a text without translation, and a placeholder without value, as they are', () => {
    i18n.set('cs');
    expect(t('zz no such text {name}')).toBe('zz no such text {name}');
    expect(t('zz {a} and {b}', { a: 1 })).toBe('zz 1 and {b}');
  });

  it('does not translate again what is already translated', () => {
    i18n.set('cs');
    const once = t('Appearance');
    expect(t(once)).toBe(once);
  });
});

describe('tn', () => {
  it('picks the English form by the count', () => {
    i18n.set('en');
    expect(tn('{count} zz item', '{count} zz items', 1)).toBe('1 zz item');
    expect(tn('{count} zz item', '{count} zz items', 0)).toBe('0 zz items');
    expect(tn('{count} zz item', '{count} zz items', 1_234, { count: '1,234' })).toBe('1,234 zz items');
  });

  it('uses the three Czech forms: one, two to four, and the rest', () => {
    const plural = Object.entries(cs).find(
      (entry): entry is [string, readonly [string, string, string]] =>
        typeof entry[1] !== 'string' && new Set(entry[1]).size === 3,
    );
    expect(plural, 'the Czech dictionary has a plural entry').toBeDefined();
    const [key, [one, few, other]] = plural!;
    i18n.set('cs');
    const fill = (text: string, count: number): string => text.replaceAll('{count}', String(count));
    expect(tn(key, key, 1)).toBe(fill(one, 1));
    expect(tn(key, key, 3)).toBe(fill(few, 3));
    expect(tn(key, key, 5)).toBe(fill(other, 5));
    expect(tn(key, key, 0)).toBe(fill(other, 0));
  });
});

describe('msg', () => {
  it('marks a text without translating it', () => {
    i18n.set('cs');
    expect(msg('Appearance')).toBe('Appearance');
  });
});

describe('rich', () => {
  it('cuts a text into plain text, placeholders and tags', () => {
    expect(rich('Run {command} or read the <docs>documentation</docs>.')).toEqual([
      { slot: null, text: 'Run ' },
      { slot: 'command', text: '' },
      { slot: null, text: ' or read the ' },
      { slot: 'docs', text: 'documentation' },
      { slot: null, text: '.' },
    ]);
  });

  it('keeps a text without markup whole', () => {
    expect(rich('Plain text')).toEqual([{ slot: null, text: 'Plain text' }]);
    expect(rich('')).toEqual([]);
  });
});

describe('the language', () => {
  it('knows its languages', () => {
    expect(LOCALES.map((option) => option.value)).toEqual(['en', 'cs']);
    expect(isLocale('cs')).toBe(true);
    expect(isLocale('de')).toBe(false);
    expect(isLocale(null)).toBe(false);
  });

  it('is told to the document and to the formatters', () => {
    i18n.set('cs');
    expect(i18n.current).toBe('cs');
    expect(i18n.tag).toBe('cs-CZ');
    expect(document.documentElement.lang).toBe('cs');
    i18n.set('en');
    expect(i18n.tag).toBe('en-GB');
    expect(document.documentElement.lang).toBe('en');
  });

  it('is remembered in the browser', () => {
    const stored = new Map<string, string>();
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => stored.get(key) ?? null,
      setItem: (key: string, value: string) => void stored.set(key, value),
    });
    try {
      i18n.set('cs');
      expect(stored.get('ottd.locale')).toBe('cs');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('decides how numbers and durations are written', () => {
    i18n.set('en');
    const english = formatDuration(3_600 * 26);
    expect(formatNumber(1234567)).toBe('1,234,567');
    i18n.set('cs');
    expect(formatNumber(1234567)).toMatch(/^1\s234\s567$/);
    expect(formatDuration(3_600 * 26)).not.toBe(english);
  });
});
