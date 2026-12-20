/** Labels and validation rules for the guided settings. */
import type { Flavor, SettingApplyMode, SettingDef, SettingValue } from './api';
import { utf8Length } from './format';
import { JGRPP_MAX_MAP_TILES_BITS } from './server-meta';

/** A staged edit; `null` is a number input left empty. */
export type DraftValue = SettingValue | null;

export interface ApplyModeView {
  label: string;
  description: string;
  classes: string;
}

export const APPLY_MODES: Record<SettingApplyMode, ApplyModeView> = {
  live: {
    label: 'Live',
    description: 'Takes effect immediately on a running server',
    classes: '!tone-ok',
  },
  restart_required: {
    label: 'Restart',
    description: 'Takes effect after a server restart',
    classes: '!tone-warn',
  },
  new_game_only: {
    label: 'New map',
    description: 'Only affects newly generated maps',
    classes: '!tone-info',
  },
};

const RAW_PREFIX = 'raw:';

/** Readable form of an entry of `pendingRestart`. */
export function pendingLabel(id: string): string {
  if (id === 'newgrf') return 'NewGRFs';
  if (id === 'openttd_version') return 'OpenTTD version';
  return id.startsWith(RAW_PREFIX) ? `${id.slice(RAW_PREFIX.length)} (raw edit)` : id;
}

export function formatNumber(value: number): string {
  return value.toLocaleString('en-US');
}

/** Human form of a setting value, for hints. */
export function describeValue(def: SettingDef, value: SettingValue): string {
  if (def.type === 'bool') return value ? 'On' : 'Off';
  if (def.type === 'enum') {
    return def.options?.find((option) => option.value === value)?.label ?? String(value);
  }
  // Years read better without a thousands separator.
  if (typeof value === 'number') return def.unit === 'year' ? String(value) : formatNumber(value);
  return value === '' ? 'empty' : String(value);
}

export const ID_TIMEKEEPING = 'economy.timekeeping_units';
export const ID_MINUTES_PER_YEAR = 'economy.minutes_per_calendar_year';
const ID_MAP_X = 'game_creation.map_x';
const ID_MAP_Y = 'game_creation.map_y';

/** What the other settings are worth, for the rules that span several of them. */
export interface ValidationContext {
  flavor?: Flavor;
  /** The staged or stored value of another setting; `undefined` when unknown. */
  lookup?: (id: string) => DraftValue | undefined;
}

/** Why a setting shows its default and cannot be edited: calendar timekeeping fixes it. */
export const CALENDAR_LOCK_HINT = 'Requires Wallclock timekeeping (Calendar always uses 12).';

/** The "range" part of a hint, mentioning what 0 stands for when it is allowed. */
export function rangeHint(def: SettingDef): string | undefined {
  if (def.min === undefined || def.max === undefined) return undefined;
  const range = `${describeValue(def, def.min)} – ${describeValue(def, def.max)}`;
  if (!def.allowZero) return `Range ${range}`;
  const zero = def.id === ID_MINUTES_PER_YEAR ? '0 (frozen calendar)' : '0 (auto / off)';
  // A range that already starts at 0 needs no separate mention.
  return def.min <= 0 ? `Range ${range}` : `${zero} or ${range}`;
}

function validateInteger(
  def: SettingDef,
  value: DraftValue,
  context: ValidationContext,
): string | undefined {
  if (typeof value !== 'number') return 'Enter a number.';
  if (!Number.isInteger(value)) return 'Enter a whole number.';
  const { min, max, step, allowZero } = def;
  if (!(allowZero && value === 0)) {
    if ((min !== undefined && value < min) || (max !== undefined && value > max)) {
      if (def.id === ID_MINUTES_PER_YEAR && allowZero) {
        return `Must be 0 (frozen) or between ${formatNumber(min ?? 0)} and ${formatNumber(max ?? 0)} in wallclock mode.`;
      }
      const range = `${describeValue(def, min ?? 0)} to ${describeValue(def, max ?? 0)}`;
      return allowZero ? `Enter 0 or a number from ${range}.` : `Enter a number from ${range}.`;
    }
    if (step !== undefined && step > 1 && value % step !== 0) {
      return `Use a multiple of ${formatNumber(step)}.`;
    }
  }
  return validateAcrossSettings(def, value, context);
}

/** Parses an integer or numeric enum value (such as `map_x = "16"`). */
function numericBits(value: DraftValue | undefined): number | undefined {
  if (typeof value === 'number') return Number.isInteger(value) ? value : undefined;
  if (typeof value === 'string' && /^-?\d+$/.test(value)) return Number(value);
  return undefined;
}

/** Cross-setting rules that depend on another setting. */
function validateAcrossSettings(
  def: SettingDef,
  value: DraftValue,
  { flavor, lookup }: ValidationContext,
): string | undefined {
  if (!lookup) return undefined;
  if (def.id === ID_MINUTES_PER_YEAR && typeof value === 'number' && value !== 12) {
    const timekeeping = lookup(ID_TIMEKEEPING);
    if (timekeeping !== undefined && timekeeping !== '1') {
      return 'Calendar timekeeping always uses 12 minutes.';
    }
  }
  if (flavor === 'jgrpp' && (def.id === ID_MAP_X || def.id === ID_MAP_Y)) {
    const selfBits = numericBits(value);
    const otherBits = numericBits(lookup(def.id === ID_MAP_X ? ID_MAP_Y : ID_MAP_X));
    if (selfBits !== undefined && otherBits !== undefined && selfBits + otherBits > JGRPP_MAX_MAP_TILES_BITS) {
      return `Width and height together are limited to 2^${JGRPP_MAX_MAP_TILES_BITS} tiles (256M): reduce one of them.`;
    }
  }
  return undefined;
}

function validateText(def: SettingDef, value: DraftValue): string | undefined {
  if (typeof value !== 'string') return 'Enter a value.';
  // An empty password is how one is removed.
  if (def.type === 'password' && value === '') return undefined;
  if (def.type === 'string' && !value.trim()) return 'A value is required.';
  if (/\p{Cc}/u.test(value)) return 'Line breaks and control characters are not allowed.';
  const text = def.type === 'string' ? value.trim() : value;
  if (def.maxBytes && utf8Length(text) > def.maxBytes) return `Use at most ${def.maxBytes} bytes.`;
  if (def.type === 'password' && text === '*') return 'OpenTTD reads “*” as no password.';
  return text.endsWith('\\') ? 'The value must not end with a backslash.' : undefined;
}

/** Mirrors the manager's checks, which remain the authority. */
export function validateSetting(
  def: SettingDef,
  value: DraftValue,
  context: ValidationContext = {},
): string | undefined {
  switch (def.type) {
    case 'int':
      return validateInteger(def, value, context);
    case 'string':
    case 'password':
      return validateText(def, value);
    case 'enum':
      // Another version may lack the option. Cross-setting rules apply as well
      // (such as JGRPP map_x + map_y <= 28).
      if (!def.options?.some((option) => option.value === value)) return 'This version does not have this option.';
      return validateAcrossSettings(def, value, context);
    case 'bool':
      return undefined;
  }
}
