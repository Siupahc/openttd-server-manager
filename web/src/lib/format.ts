import { i18n, t } from './i18n.svelte';

/**
 * A formatter of the current language, built once per language: `build` gets
 * the BCP 47 tag to hand to `Intl`.
 */
export function localized<T>(build: (tag: string) => T): () => T {
  const cache = new Map<string, T>();
  return () => {
    const { tag } = i18n;
    let formatter = cache.get(tag);
    if (formatter === undefined) {
      formatter = build(tag);
      cache.set(tag, formatter);
    }
    return formatter;
  };
}

const clockFormat = localized(
  (tag) =>
    new Intl.DateTimeFormat(tag, {
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      fractionalSecondDigits: 3,
    }),
);

const timeFormat = localized(
  (tag) => new Intl.DateTimeFormat(tag, { hour: '2-digit', minute: '2-digit', second: '2-digit' }),
);

const dateTimeFormat = localized(
  (tag) => new Intl.DateTimeFormat(tag, { dateStyle: 'medium', timeStyle: 'medium' }),
);

export function formatClock(epochMs: number): string {
  return clockFormat().format(epochMs);
}

export function formatDateTime(value: number | string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? String(value) : dateTimeFormat().format(date);
}

export function formatDuration(totalSeconds: number): string {
  const seconds = Math.max(0, Math.floor(totalSeconds));
  const days = Math.floor(seconds / 86_400);
  const hours = Math.floor((seconds % 86_400) / 3_600);
  const minutes = Math.floor((seconds % 3_600) / 60);
  if (days > 0) return t('{days}d {hours}h {minutes}m', { days, hours, minutes });
  if (hours > 0) return t('{hours}h {minutes}m', { hours, minutes });
  if (minutes > 0) return t('{minutes}m {seconds}s', { minutes, seconds: seconds % 60 });
  return t('{seconds}s', { seconds });
}

const oneDecimalFormat = localized(
  (tag) =>
    new Intl.NumberFormat(tag, { minimumFractionDigits: 1, maximumFractionDigits: 1, useGrouping: false }),
);

export function formatLatency(ms: number): string {
  if (ms < 1) return '<1 ms';
  return ms < 10 ? `${oneDecimalFormat().format(ms)} ms` : `${Math.round(ms)} ms`;
}

/** Prefixes numeric versions with `v`, leaving labels such as `dev` untouched. */
export function formatVersion(version: string): string {
  return /^\d/.test(version) ? `v${version}` : version;
}

/** Wall clock time without milliseconds, for terminal lines. */
export function formatTime(value: number | string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? '--:--:--' : timeFormat().format(date);
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 1) return '0 B';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  const exponent = Math.min(Math.floor(Math.log2(bytes) / 10), units.length - 1);
  const value = bytes / 1024 ** exponent;
  const text = exponent === 0 || value >= 100 ? String(Math.round(value)) : oneDecimalFormat().format(value);
  return `${text} ${units[exponent]}`;
}

const integerFormat = localized((tag) => new Intl.NumberFormat(tag, { maximumFractionDigits: 0 }));

export function formatNumber(value: number): string {
  return integerFormat().format(value);
}

/** An amount in OpenTTD's base currency, such as `£1,250,000` or `-£45,000`. */
export function formatCurrency(amount: number): string {
  const rounded = Math.round(amount);
  return `${rounded < 0 ? '-' : ''}£${integerFormat().format(Math.abs(rounded))}`;
}

const compactFormat = localized(
  (tag) => new Intl.NumberFormat(tag, { maximumFractionDigits: 1, useGrouping: false }),
);

/** The short form for chart ticks and tight spots: `£1.2M`, `£450k`. */
export function formatCurrencyCompact(amount: number): string {
  const units = ['', 'k', 'M', 'B', 'T'];
  let value = Math.abs(amount);
  let unit = 0;
  // 999,950 would round to "1000k", so it already counts as the next unit.
  while (value >= 999.95 && unit < units.length - 1) {
    value /= 1_000;
    unit += 1;
  }
  const digits = unit === 0 || value >= 99.95 ? 0 : 1;
  const rounded = Number(value.toFixed(digits));
  const text = compactFormat().format(rounded);
  return `${amount < 0 && rounded !== 0 ? '-' : ''}£${text}${units[unit]}`;
}

/** `just now`, `5m ago`, `3h ago`, then the full date. */
export function formatRelative(value: string, nowMs: number): string {
  const time = Date.parse(value);
  if (Number.isNaN(time)) return value;
  const seconds = Math.floor((nowMs - time) / 1_000);
  if (seconds < 45) return t('just now');
  if (seconds < 3_600) return t('{minutes}m ago', { minutes: Math.max(1, Math.floor(seconds / 60)) });
  if (seconds < 86_400) return t('{hours}h ago', { hours: Math.floor(seconds / 3_600) });
  return formatDateTime(value);
}

/** A link taken from third party data, only if it leads to a web page. */
export function webUrl(url: string | undefined): string | undefined {
  return url && /^https?:\/\//i.test(url) ? url : undefined;
}

export function capitalize(value: string): string {
  return value.charAt(0).toUpperCase() + value.slice(1);
}

/** Length of a string in UTF-8 bytes, the unit of OpenTTD's limits. */
export function utf8Length(value: string): number {
  return new TextEncoder().encode(value).length;
}
