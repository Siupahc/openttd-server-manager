/** A wall clock that only ticks while something on screen reads it. */
import { createSubscriber } from 'svelte/reactivity';

const subscribe = createSubscriber((update) => {
  const timer = setInterval(update, 1_000);
  return () => clearInterval(timer);
});

/** Current time in epoch milliseconds, refreshed every second for readers. */
export function now(): number {
  subscribe();
  return Date.now();
}
