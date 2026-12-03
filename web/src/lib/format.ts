const clockFormat = new Intl.DateTimeFormat('en-GB', {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  fractionalSecondDigits: 3,
});

const timeFormat = new Intl.DateTimeFormat('en-GB', {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
});

const dateTimeFormat = new Intl.DateTimeFormat('en-GB', {
  dateStyle: 'medium',
  timeStyle: 'medium',
});

export function formatClock(epochMs: number): string {
  return clockFormat.format(epochMs);
}

export function formatDateTime(value: number | string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? String(value) : dateTimeFormat.format(date);
}

export function formatDuration(totalSeconds: number): string {
  const seconds = Math.max(0, Math.floor(totalSeconds));
  const days = Math.floor(seconds / 86_400);
  const hours = Math.floor((seconds % 86_400) / 3_600);
  const minutes = Math.floor((seconds % 3_600) / 60);
  if (days > 0) return `${days}d ${hours}h ${minutes}m`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  if (minutes > 0) return `${minutes}m ${seconds % 60}s`;
  return `${seconds}s`;
}

export function formatLatency(ms: number): string {
  if (ms < 1) return '<1 ms';
  return ms < 10 ? `${ms.toFixed(1)} ms` : `${Math.round(ms)} ms`;
}

/** Prefixes numeric versions with `v`, leaving labels such as `dev` untouched. */
export function formatVersion(version: string): string {
  return /^\d/.test(version) ? `v${version}` : version;
}

/** Wall clock time without milliseconds, for terminal lines. */
export function formatTime(value: number | string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? '--:--:--' : timeFormat.format(date);
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 1) return '0 B';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  const exponent = Math.min(Math.floor(Math.log2(bytes) / 10), units.length - 1);
  const value = bytes / 1024 ** exponent;
  const text = exponent === 0 || value >= 100 ? String(Math.round(value)) : value.toFixed(1);
  return `${text} ${units[exponent]}`;
}

const integerFormat = new Intl.NumberFormat('en-GB', { maximumFractionDigits: 0 });

export function formatNumber(value: number): string {
  return integerFormat.format(value);
}

/** An amount in OpenTTD's base currency, such as `£1,250,000` or `-£45,000`. */
export function formatCurrency(amount: number): string {
  const rounded = Math.round(amount);
  return `${rounded < 0 ? '-' : ''}£${integerFormat.format(Math.abs(rounded))}`;
}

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
  const text = String(Number(value.toFixed(digits)));
  return `${amount < 0 && Number(text) !== 0 ? '-' : ''}£${text}${units[unit]}`;
}

/** `just now`, `5m ago`, `3h ago`, then the full date. */
export function formatRelative(value: string, nowMs: number): string {
  const time = Date.parse(value);
  if (Number.isNaN(time)) return value;
  const seconds = Math.floor((nowMs - time) / 1_000);
  if (seconds < 45) return 'just now';
  if (seconds < 3_600) return `${Math.max(1, Math.floor(seconds / 60))}m ago`;
  if (seconds < 86_400) return `${Math.floor(seconds / 3_600)}h ago`;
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
