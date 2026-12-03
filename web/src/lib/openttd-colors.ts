/**
 * OpenTTD's sixteen company colours, in palette order, with shades picked to
 * stay readable on the dark surfaces of the UI (all at least 3:1 on zinc-900).
 *
 * These are the game's identities, so several pairs are close to each other,
 * notably for colour-blind readers: never let a colour be the only thing that
 * names a company.
 */
export interface CompanyColour {
  name: string;
  hex: string;
}

export const COMPANY_COLOURS: readonly CompanyColour[] = [
  { name: 'Dark Blue', hex: '#6674e8' },
  { name: 'Pale Green', hex: '#a7d8a0' },
  { name: 'Pink', hex: '#f9a8d4' },
  { name: 'Yellow', hex: '#facc15' },
  { name: 'Red', hex: '#ef4444' },
  { name: 'Light Blue', hex: '#7dd3fc' },
  { name: 'Green', hex: '#4ade80' },
  { name: 'Dark Green', hex: '#15a34a' },
  { name: 'Blue', hex: '#2f9bff' },
  { name: 'Cream', hex: '#e8d8a8' },
  { name: 'Mauve', hex: '#c58bb0' },
  { name: 'Purple', hex: '#a855f7' },
  { name: 'Orange', hex: '#fb923c' },
  { name: 'Brown', hex: '#b9825a' },
  { name: 'Grey', hex: '#9ca3af' },
  { name: 'White', hex: '#f4f4f5' },
];

const UNKNOWN_COLOUR: CompanyColour = { name: 'Unknown', hex: '#71717a' };

export function companyColour(index: number): CompanyColour {
  return COMPANY_COLOURS[index] ?? UNKNOWN_COLOUR;
}
