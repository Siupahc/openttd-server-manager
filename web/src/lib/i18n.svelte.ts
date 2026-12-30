/**
 * The UI language.
 *
 * The English text in the source is the key: `t('Save changes')` returns it as
 * is in English and looks it up in the dictionary of the other languages
 * (`src/locales/<locale>/`). A text that has no translation stays English.
 * See `src/locales/README.md` for the conventions.
 *
 * The language is kept per browser, and per account once signed in: see
 * `auth.setLanguage`.
 */
import cs from '../locales/cs';

export type Locale = 'en' | 'cs';

/** Values for the `{name}` placeholders of a text. */
export type Params = Readonly<Record<string, string | number>>;

/** A translated text, or its plural forms: one (1), few (2 to 4) and other (0, 5 and more). */
export type Message = string | readonly [one: string, few: string, other: string];

export type Messages = Readonly<Record<string, Message>>;

export interface LocaleOption {
  value: Locale;
  /** The name of the language, in that language. */
  label: string;
  /** BCP 47 tag used to format dates and numbers. */
  tag: string;
}

export const LOCALES: readonly LocaleOption[] = [
  { value: 'en', label: 'English', tag: 'en-GB' },
  { value: 'cs', label: 'Čeština', tag: 'cs-CZ' },
];

const DICTIONARIES: Readonly<Record<Locale, Messages | null>> = { en: null, cs };

const STORAGE_KEY = 'ottd.locale';
const DEFAULT_LOCALE: Locale = 'en';

export function isLocale(value: unknown): value is Locale {
  return LOCALES.some((option) => option.value === value);
}

/** The stored choice, or else the first language of the browser that is supported. */
function initialLocale(): Locale {
  try {
    const stored = localStorage.getItem(STORAGE_KEY);
    if (isLocale(stored)) return stored;
  } catch {
    // Storage may be unavailable; fall back to the browser's languages.
  }
  const preferred = typeof navigator === 'undefined' ? [] : (navigator.languages ?? [navigator.language]);
  for (const tag of preferred) {
    const language = tag?.toLowerCase().split('-')[0];
    if (isLocale(language)) return language;
  }
  return DEFAULT_LOCALE;
}

class I18nStore {
  current = $state<Locale>(initialLocale());

  constructor() {
    apply(this.current);
  }

  /** Switches the language and remembers it in this browser. */
  set(next: Locale): void {
    this.current = next;
    apply(next);
    try {
      localStorage.setItem(STORAGE_KEY, next);
    } catch {
      // The choice still holds for this page; it only won't be remembered.
    }
  }

  get option(): LocaleOption {
    return LOCALES.find((option) => option.value === this.current) ?? LOCALES[0];
  }

  /** The tag to hand to `Intl` formatters. */
  get tag(): string {
    return this.option.tag;
  }
}

function apply(locale: Locale): void {
  if (typeof document !== 'undefined') document.documentElement.lang = locale;
}

export const i18n = new I18nStore();

const PLACEHOLDER = /\{(\w+)\}/g;

function interpolate(text: string, params: Params): string {
  return text.replace(PLACEHOLDER, (match, name: string) =>
    Object.hasOwn(params, name) ? String(params[name]) : match,
  );
}

/**
 * Translates an English text, filling in its `{name}` placeholders.
 *
 * Reads the current language, so it is reactive wherever Svelte tracks state.
 * Never call it at the top level of a module: mark such texts with {@link msg}
 * and translate them where they are shown.
 */
export function t(source: string, params?: Params): string {
  const entry = DICTIONARIES[i18n.current]?.[source];
  const text = entry === undefined ? source : typeof entry === 'string' ? entry : entry[2];
  return params ? interpolate(text, params) : text;
}

const pluralRules = new Map<Locale, Intl.PluralRules>();

function pluralIndex(locale: Locale, count: number): 0 | 1 | 2 {
  let rules = pluralRules.get(locale);
  if (!rules) {
    rules = new Intl.PluralRules(locale);
    pluralRules.set(locale, rules);
  }
  const category = rules.select(count);
  return category === 'one' ? 0 : category === 'few' ? 1 : 2;
}

/**
 * Translates a text that depends on a number: `tn('{count} player', '{count}
 * players', players.length)`. `{count}` is filled in with the number unless
 * `params` gives it, for example formatted. The singular is the dictionary key.
 */
export function tn(one: string, other: string, count: number, params?: Params): string {
  const entry = DICTIONARIES[i18n.current]?.[one];
  let text: string;
  if (entry === undefined) text = count === 1 ? one : other;
  else if (typeof entry === 'string') text = entry;
  else text = entry[pluralIndex(i18n.current, count)];
  return interpolate(text, { count, ...params });
}

/**
 * Marks an English text for translation without translating it: for constants
 * defined at the top level of a module. Pass the result to {@link t} where it
 * is shown.
 */
export function msg(source: string): string {
  return source;
}

/** A piece of a text cut up by {@link rich}. */
export interface RichPart {
  /** The name of the placeholder or tag, or `null` for plain text. */
  slot: string | null;
  /** The plain text, or what a tag encloses. Empty for a placeholder. */
  text: string;
}

const RICH = /\{(\w+)\}|<(\w+)>(.*?)<\/\2>/gs;

/**
 * Cuts a translated text into plain text and named slots, for texts that have
 * markup inside: `rich(t('Run {command} or read the <docs>documentation</docs>.'))`
 * gives the parts to render with `{#each}`, where the component decides what a
 * `command` or `docs` slot looks like. Word order is then up to the translation.
 */
export function rich(text: string): RichPart[] {
  const parts: RichPart[] = [];
  let last = 0;
  for (const match of text.matchAll(RICH)) {
    if (match.index > last) parts.push({ slot: null, text: text.slice(last, match.index) });
    parts.push({ slot: match[1] ?? match[2], text: match[3] ?? '' });
    last = match.index + match[0].length;
  }
  if (last < text.length) parts.push({ slot: null, text: text.slice(last) });
  return parts;
}
