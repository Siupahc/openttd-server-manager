import { msg } from './i18n.svelte';

/**
 * OpenTTD's sixteen company colours, in palette order, with shades picked to
 * stay readable on the dark surfaces of the UI (all at least 3:1 on zinc-900).
 *
 * These are the game's identities, so several pairs are close to each other,
 * notably for colour-blind readers: never let a colour be the only thing that
 * names a company.
 */
export interface CompanyColour {
  /** English, marked for translation: pass it to `t()` where it is shown. */
  name: string;
  hex: string;
}

export const COMPANY_COLOURS: readonly CompanyColour[] = [
  { name: msg('Dark Blue'), hex: '#6674e8' },
  { name: msg('Pale Green'), hex: '#a7d8a0' },
  { name: msg('Pink'), hex: '#f9a8d4' },
  { name: msg('Yellow'), hex: '#facc15' },
  { name: msg('Red'), hex: '#ef4444' },
  { name: msg('Light Blue'), hex: '#7dd3fc' },
  { name: msg('Green'), hex: '#4ade80' },
  { name: msg('Dark Green'), hex: '#15a34a' },
  { name: msg('Blue'), hex: '#2f9bff' },
  { name: msg('Cream'), hex: '#e8d8a8' },
  { name: msg('Mauve'), hex: '#c58bb0' },
  { name: msg('Purple'), hex: '#a855f7' },
  { name: msg('Orange'), hex: '#fb923c' },
  { name: msg('Brown'), hex: '#b9825a' },
  { name: msg('Grey'), hex: '#9ca3af' },
  { name: msg('White'), hex: '#f4f4f5' },
];

const UNKNOWN_COLOUR: CompanyColour = { name: msg('Unknown'), hex: '#71717a' };

export function companyColour(index: number): CompanyColour {
  return COMPANY_COLOURS[index] ?? UNKNOWN_COLOUR;
}
