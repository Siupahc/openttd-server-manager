/** Scales and ticks of the SVG charts. */
import { msg, t } from './i18n.svelte';

/** Not from `Intl`: the game's own abbreviations are used, and its years go beyond a `Date`. */
const MONTHS = [
  msg('Jan'),
  msg('Feb'),
  msg('Mar'),
  msg('Apr'),
  msg('May'),
  msg('Jun'),
  msg('Jul'),
  msg('Aug'),
  msg('Sep'),
  msg('Oct'),
  msg('Nov'),
  msg('Dec'),
];

/** `Mar 1950`, or `5 Mar 1950` with the day. Takes a `YYYY-MM-DD` game date. */
export function formatGameDate(gameDate: string, withDay = true): string {
  const [year, month, day] = gameDate.split('-').map(Number);
  const name = MONTHS[month - 1];
  if (!name) return gameDate;
  return withDay
    ? t('{day} {month} {year}', { day, month: t(name), year })
    : t('{month} {year}', { month: t(name), year });
}

/**
 * The day number of a `YYYY-MM-DD` game date. Not a `Date`: OpenTTD's years go
 * far beyond what it can hold. Counts from March, so that leap days come last.
 */
export function gameDay(gameDate: string): number {
  const [year = 0, month = 1, day = 1] = gameDate.split('-').map(Number);
  const y = month > 2 ? year : year - 1;
  const leapDays = Math.floor(y / 4) - Math.floor(y / 100) + Math.floor(y / 400);
  return y * 365 + leapDays + Math.floor((153 * ((month + 9) % 12) + 2) / 5) + day - 1;
}

/** Rounds a step up to 1, 2, 2.5 or 5 times a power of ten, as a whole number. */
function niceStep(rough: number): number {
  const magnitude = 10 ** Math.floor(Math.log10(rough));
  const scaled = rough / magnitude;
  const factor = [1, 2, 2.5, 5, 10].find((candidate) => scaled <= candidate) ?? 10;
  return Math.max(1, Math.ceil(factor * magnitude));
}

/** Evenly spaced whole values covering all of `values` as well as zero. */
export function niceTicks(values: readonly number[], count = 4): number[] {
  const low = Math.min(0, ...values);
  let high = Math.max(0, ...values);
  if (high === low) high = low + count;
  const step = niceStep((high - low) / count);
  const first = Math.floor(low / step);
  const last = Math.ceil(high / step);
  return Array.from({ length: last - first + 1 }, (_, index) => (first + index) * step);
}

/** Moves label positions apart so that none are closer than `gap`, within the bounds. */
export function spread(
  positions: readonly number[],
  gap: number,
  top: number,
  bottom: number,
): number[] {
  const order = positions.map((_, index) => index).sort((a, b) => positions[a] - positions[b]);
  const placed = positions.slice();
  let floor = top;
  for (const index of order) {
    placed[index] = Math.max(positions[index], floor);
    floor = placed[index] + gap;
  }
  let ceiling = bottom;
  for (const index of order.reverse()) {
    placed[index] = Math.min(placed[index], ceiling);
    ceiling = placed[index] - gap;
  }
  return placed;
}
