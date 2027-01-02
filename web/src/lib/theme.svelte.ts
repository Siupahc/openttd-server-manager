/**
 * The UI theme, chosen per browser.
 *
 * index.html applies the stored theme before first paint; this module keeps
 * `<html data-theme>`, the stored preference and the browser chrome colour in
 * step when the user switches.
 */
import { msg } from './i18n.svelte';

export type ThemeName = 'signal' | 'pixel';

export interface ThemeOption {
  value: ThemeName;
  label: string;
  /** In English: translate it where it is shown. */
  description: string;
  /** Canvas, surface and accent, for previews. */
  swatches: readonly [string, string, string];
}

export const THEMES: readonly ThemeOption[] = [
  {
    value: 'signal',
    label: 'Signal',
    description: msg('Graphite and signal lamps, condensed type, split-flap figures.'),
    swatches: ['#0c0d0f', '#131518', '#ff6a13'],
  },
  {
    value: 'pixel',
    label: 'Pixel',
    description: msg('Warm bevelled panels and pixel type, after the classic game look.'),
    swatches: ['#17120e', '#261e17', '#ff7a1a'],
  },
];

/** Must match the key and default read by the inline script in index.html. */
const STORAGE_KEY = 'ottd.theme';
const DEFAULT_THEME: ThemeName = 'signal';

function isTheme(value: unknown): value is ThemeName {
  return THEMES.some((option) => option.value === value);
}

function initialTheme(): ThemeName {
  const applied = document.documentElement.dataset.theme;
  return isTheme(applied) ? applied : DEFAULT_THEME;
}

class ThemeStore {
  current = $state<ThemeName>(initialTheme());

  constructor() {
    apply(this.current);
  }

  set(next: ThemeName): void {
    this.current = next;
    apply(next);
    try {
      localStorage.setItem(STORAGE_KEY, next);
    } catch {
      // The choice still holds for this page; it only won't be remembered.
    }
  }

  /** Switches to the next theme in the list. */
  cycle(): void {
    const index = THEMES.findIndex((option) => option.value === this.current);
    this.set(THEMES[(index + 1) % THEMES.length].value);
  }

  get option(): ThemeOption {
    return THEMES.find((option) => option.value === this.current) ?? THEMES[0];
  }
}

function apply(name: ThemeName): void {
  const root = document.documentElement;
  root.dataset.theme = name;
  const canvas = THEMES.find((option) => option.value === name)?.swatches[0];
  if (canvas) document.querySelector('meta[name="theme-color"]')?.setAttribute('content', canvas);
}

export const theme = new ThemeStore();
