import { describe, expect, it } from 'vitest';
import type { SettingDef } from './api';
import {
  describeValue,
  ID_MINUTES_PER_YEAR,
  ID_TIMEKEEPING,
  pendingLabel,
  rangeHint,
  validateSetting,
  type DraftValue,
} from './settings-meta';

function def(overrides: Partial<SettingDef> = {}): SettingDef {
  return {
    id: 'section.key',
    section: 'section',
    key: 'key',
    file: 'openttd.cfg',
    category: 'general',
    label: 'Setting',
    description: '',
    type: 'int',
    applyMode: 'live',
    default: 0,
    ...overrides,
  };
}

const lookupOf =
  (values: Record<string, DraftValue>) =>
  (id: string): DraftValue | undefined =>
    values[id];

describe('validateSetting: int', () => {
  const bounded = def({ min: 10, max: 100 });

  it('accepts whole numbers within the bounds, bounds included', () => {
    for (const value of [10, 55, 100]) expect(validateSetting(bounded, value)).toBeUndefined();
  });

  it('rejects numbers outside the bounds', () => {
    for (const value of [9, 101, 0]) {
      expect(validateSetting(bounded, value)).toBe('Enter a number from 10 to 100.');
    }
  });

  it('rejects empty inputs, text and fractions', () => {
    expect(validateSetting(bounded, null)).toBe('Enter a number.');
    expect(validateSetting(bounded, '20')).toBe('Enter a number.');
    expect(validateSetting(bounded, 20.5)).toBe('Enter a whole number.');
    expect(validateSetting(bounded, Number.NaN)).toBe('Enter a whole number.');
  });

  it('requires a multiple of the step', () => {
    const stepped = def({ min: 0, max: 5000, step: 1000 });
    expect(validateSetting(stepped, 3000)).toBeUndefined();
    expect(validateSetting(stepped, 1500)).toBe('Use a multiple of 1,000.');
  });

  it('accepts 0 outside the bounds only with allowZero', () => {
    const zero = def({ min: 10, max: 100, step: 10, allowZero: true });
    expect(validateSetting(zero, 0)).toBeUndefined();
    expect(validateSetting(zero, 5)).toBe('Enter 0 or a number from 10 to 100.');
  });
});

describe('validateSetting: minutes per calendar year', () => {
  const minutes = def({ id: ID_MINUTES_PER_YEAR, min: 12, max: 10_080, allowZero: true });

  it('explains the wallclock range', () => {
    expect(validateSetting(minutes, 5)).toBe(
      'Must be 0 (frozen) or between 12 and 10,080 in wallclock mode.',
    );
  });

  it('only allows 12 with calendar timekeeping', () => {
    const calendar = { lookup: lookupOf({ [ID_TIMEKEEPING]: '0' }) };
    expect(validateSetting(minutes, 12, calendar)).toBeUndefined();
    for (const value of [0, 60]) {
      expect(validateSetting(minutes, value, calendar)).toBe(
        'Calendar timekeeping always uses 12 minutes.',
      );
    }
  });

  it('allows any value in range with wallclock or unknown timekeeping', () => {
    const wallclock = { lookup: lookupOf({ [ID_TIMEKEEPING]: '1' }) };
    expect(validateSetting(minutes, 60, wallclock)).toBeUndefined();
    expect(validateSetting(minutes, 0, wallclock)).toBeUndefined();
    expect(validateSetting(minutes, 60, { lookup: lookupOf({}) })).toBeUndefined();
    expect(validateSetting(minutes, 60)).toBeUndefined();
  });
});

describe('validateSetting: JGRPP map size', () => {
  const tooBig = 'Width and height together are limited to 2^28 tiles (256M): reduce one of them.';
  const mapX = def({ id: 'game_creation.map_x', min: 6, max: 20 });
  const mapY = def({ id: 'game_creation.map_y', min: 6, max: 20 });

  it('limits map_x + map_y to 28, from either side', () => {
    const otherY = { flavor: 'jgrpp' as const, lookup: lookupOf({ 'game_creation.map_y': 12 }) };
    const otherX = { flavor: 'jgrpp' as const, lookup: lookupOf({ 'game_creation.map_x': 12 }) };
    expect(validateSetting(mapX, 16, otherY)).toBeUndefined();
    expect(validateSetting(mapX, 17, otherY)).toBe(tooBig);
    expect(validateSetting(mapY, 16, otherX)).toBeUndefined();
    expect(validateSetting(mapY, 17, otherX)).toBe(tooBig);
  });

  it('also applies to numeric enum values', () => {
    const options = ['12', '16', '17'].map((value) => ({ value, label: value }));
    const enumX = def({ id: 'game_creation.map_x', type: 'enum', options });
    const context = { flavor: 'jgrpp' as const, lookup: lookupOf({ 'game_creation.map_y': '12' }) };
    expect(validateSetting(enumX, '16', context)).toBeUndefined();
    expect(validateSetting(enumX, '17', context)).toBe(tooBig);
  });

  it('does not apply to vanilla or when the other side is unknown', () => {
    const lookup = lookupOf({ 'game_creation.map_y': 20 });
    expect(validateSetting(mapX, 20, { flavor: 'vanilla', lookup })).toBeUndefined();
    expect(validateSetting(mapX, 20, { flavor: 'jgrpp', lookup: lookupOf({}) })).toBeUndefined();
    expect(
      validateSetting(mapX, 20, {
        flavor: 'jgrpp',
        lookup: lookupOf({ 'game_creation.map_y': null }),
      }),
    ).toBeUndefined();
  });
});

describe('validateSetting: string and password', () => {
  const text = def({ type: 'string', default: '', maxBytes: 8 });
  const password = def({ type: 'password', default: '', maxBytes: 8 });

  it('requires a non-blank string', () => {
    expect(validateSetting(text, '')).toBe('A value is required.');
    expect(validateSetting(text, '   ')).toBe('A value is required.');
    expect(validateSetting(text, null)).toBe('Enter a value.');
    expect(validateSetting(text, 3)).toBe('Enter a value.');
  });

  it('rejects control characters', () => {
    for (const value of ['a\nb', 'a\tb', 'a\u0000']) {
      expect(validateSetting(text, value)).toBe(
        'Line breaks and control characters are not allowed.',
      );
    }
  });

  it('counts maxBytes in UTF-8, after trimming strings', () => {
    expect(validateSetting(text, '  abcdefgh  ')).toBeUndefined();
    expect(validateSetting(text, 'éééé')).toBeUndefined();
    expect(validateSetting(text, 'ééééé')).toBe('Use at most 8 bytes.');
    expect(validateSetting(password, '  abcdefgh')).toBe('Use at most 8 bytes.');
  });

  it('rejects a trailing backslash only', () => {
    expect(validateSetting(text, 'a\\b')).toBeUndefined();
    expect(validateSetting(text, 'ab\\')).toBe('The value must not end with a backslash.');
    expect(validateSetting(password, 'ab\\')).toBe('The value must not end with a backslash.');
  });

  it('lets an empty password clear it but rejects "*"', () => {
    expect(validateSetting(password, '')).toBeUndefined();
    expect(validateSetting(password, '*')).toBe('OpenTTD reads “*” as no password.');
    expect(validateSetting(password, '**')).toBeUndefined();
    expect(validateSetting(text, '*')).toBeUndefined();
  });
});

describe('validateSetting: enum and bool', () => {
  const choice = def({ type: 'enum', default: 'a', options: [{ value: 'a', label: 'Alpha' }] });

  it('only accepts a listed option', () => {
    expect(validateSetting(choice, 'a')).toBeUndefined();
    expect(validateSetting(choice, 'b')).toBe('This version does not have this option.');
    expect(validateSetting(def({ type: 'enum' }), 'a')).toBe(
      'This version does not have this option.',
    );
  });

  it('accepts booleans', () => {
    expect(validateSetting(def({ type: 'bool' }), true)).toBeUndefined();
    expect(validateSetting(def({ type: 'bool' }), false)).toBeUndefined();
  });
});

describe('describeValue', () => {
  it('names booleans and enum options', () => {
    expect(describeValue(def({ type: 'bool' }), true)).toBe('On');
    expect(describeValue(def({ type: 'bool' }), false)).toBe('Off');
    const choice = def({ type: 'enum', options: [{ value: 'a', label: 'Alpha' }] });
    expect(describeValue(choice, 'a')).toBe('Alpha');
    expect(describeValue(choice, 'z')).toBe('z');
  });

  it('separates thousands, except for years', () => {
    expect(describeValue(def(), 1_000_000)).toBe('1,000,000');
    expect(describeValue(def({ unit: 'year' }), 2050)).toBe('2050');
  });

  it('names an empty string', () => {
    expect(describeValue(def({ type: 'string' }), '')).toBe('empty');
    expect(describeValue(def({ type: 'string' }), 'x')).toBe('x');
  });
});

describe('rangeHint', () => {
  it('needs both bounds', () => {
    expect(rangeHint(def({ min: 1 }))).toBeUndefined();
    expect(rangeHint(def({ max: 1 }))).toBeUndefined();
  });

  it('formats the range and mentions what 0 stands for', () => {
    expect(rangeHint(def({ min: 1, max: 5000 }))).toBe('Range 1 – 5,000');
    expect(rangeHint(def({ min: 10, max: 20, allowZero: true }))).toBe('0 (auto / off) or 10 – 20');
    expect(rangeHint(def({ id: ID_MINUTES_PER_YEAR, min: 12, max: 20, allowZero: true }))).toBe(
      '0 (frozen calendar) or 12 – 20',
    );
    expect(rangeHint(def({ min: 0, max: 20, allowZero: true }))).toBe('Range 0 – 20');
  });
});

describe('pendingLabel', () => {
  it('makes pending restart entries readable', () => {
    expect(pendingLabel('newgrf')).toBe('NewGRFs');
    expect(pendingLabel('openttd_version')).toBe('OpenTTD version');
    expect(pendingLabel('raw:openttd.cfg')).toBe('openttd.cfg (raw edit)');
    expect(pendingLabel('network.max_clients')).toBe('network.max_clients');
  });
});
