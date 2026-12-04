/** Labels and validation rules for the guided settings. */
import type { SettingApplyMode, SettingDef, SettingValue } from './api';
import { utf8Length } from './format';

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

function validateInteger(def: SettingDef, value: DraftValue): string | undefined {
  if (typeof value !== 'number') return 'Enter a number.';
  if (!Number.isInteger(value)) return 'Enter a whole number.';
  const { min, max, step, allowZero } = def;
  if (allowZero && value === 0) return undefined;
  if ((min !== undefined && value < min) || (max !== undefined && value > max)) {
    const range = `${describeValue(def, min ?? 0)} to ${describeValue(def, max ?? 0)}`;
    return allowZero ? `Enter 0 or a number from ${range}.` : `Enter a number from ${range}.`;
  }
  if (step !== undefined && step > 1 && value % step !== 0) {
    return `Use a multiple of ${formatNumber(step)}.`;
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
export function validateSetting(def: SettingDef, value: DraftValue): string | undefined {
  switch (def.type) {
    case 'int':
      return validateInteger(def, value);
    case 'string':
    case 'password':
      return validateText(def, value);
    case 'bool':
    case 'enum':
      return undefined;
  }
}
