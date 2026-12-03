/** Scales and ticks of the SVG charts. */

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** `Mar 1950`, or `5 Mar 1950` with the day. Takes a `YYYY-MM-DD` game date. */
export function formatGameDate(gameDate: string, withDay = true): string {
  const [year, month, day] = gameDate.split('-').map(Number);
  const name = MONTHS[month - 1];
  if (!name) return gameDate;
  return withDay ? `${day} ${name} ${year}` : `${name} ${year}`;
}

/** Rounds a step up to 1, 2, 2.5 or 5 times a power of ten. */
function niceStep(rough: number, integer: boolean): number {
  const magnitude = 10 ** Math.floor(Math.log10(rough));
  const scaled = rough / magnitude;
  const factor = [1, 2, 2.5, 5, 10].find((candidate) => scaled <= candidate) ?? 10;
  const step = factor * magnitude;
  return integer ? Math.max(1, Math.ceil(step)) : step;
}

/** Evenly spaced round values covering all of `values` as well as zero. */
export function niceTicks(values: readonly number[], integer: boolean, count = 4): number[] {
  const low = Math.min(0, ...values);
  let high = Math.max(0, ...values);
  if (high === low) high = low + (integer ? count : 1);
  const step = niceStep((high - low) / count, integer);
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
