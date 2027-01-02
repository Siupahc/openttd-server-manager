import { describe, expect, it } from 'vitest';
import cs, { parts } from './cs';

/** Every source file of the UI, tests excluded. */
const sources = import.meta.glob<string>(
  ['../**/*.svelte', '../**/*.ts', '!../**/*.test.ts', '!../locales/**', '!../lib/i18n.svelte.ts'],
  {
    query: '?raw',
    import: 'default',
    eager: true,
  },
);

const LITERAL = String.raw`'(?:\\.|[^'\\\n])*'|"(?:\\.|[^"\\\n])*"|` + '`(?:\\\\.|[^`\\\\])*`';
/** `t('…')`, `msg('…')` and the singular of `tn('…', '…', count)`. */
const CALL = new RegExp(String.raw`(?<![\w.$])(t|tn|msg)\(\s*(${LITERAL})`, 'g');
/** A call whose text is not a literal cannot be checked, nor translated. */
const DYNAMIC = /(?<![\w.$])(?:tn|msg)\(\s*(?![\s'"`])/g;

function unquote(literal: string): string {
  if (literal.startsWith('`') && literal.includes('${')) {
    throw new Error(`template literal with \${} cannot be translated: ${literal}`);
  }
  // The literals were matched by the expression above: evaluating one only unescapes it.
  return new Function(`return ${literal};`)() as string;
}

function usedTexts(): Map<string, string> {
  const used = new Map<string, string>();
  for (const [file, content] of Object.entries(sources)) {
    for (const match of content.matchAll(CALL)) used.set(unquote(match[2]), file);
  }
  return used;
}

describe('Czech dictionary', () => {
  const used = usedTexts();

  it('finds the texts of the UI', () => {
    expect(used.size).toBeGreaterThan(100);
  });

  it('translates every text of the UI', () => {
    const missing = [...used].filter(([text]) => !(text in cs)).map(([text, file]) => `${file}: ${text}`);
    expect(missing).toEqual([]);
  });

  it('has no translation that the UI does not use', () => {
    const unused = Object.entries(parts).flatMap(([name, messages]) =>
      Object.keys(messages)
        .filter((text) => !used.has(text))
        .map((text) => `${name}: ${text}`),
    );
    expect(unused).toEqual([]);
  });

  it('translates a text the same way everywhere', () => {
    const conflicts: string[] = [];
    const seen = new Map<string, string>();
    for (const [name, messages] of Object.entries(parts)) {
      for (const [text, translation] of Object.entries(messages)) {
        const value = JSON.stringify(translation);
        const previous = seen.get(text);
        if (previous !== undefined && previous !== value) conflicts.push(`${name}: ${text}`);
        seen.set(text, value);
      }
    }
    expect(conflicts).toEqual([]);
  });

  it('keeps the placeholders of every text', () => {
    const placeholders = (text: string): string[] =>
      [...text.matchAll(/\{(\w+)\}|<\/(\w+)>/g)].map((match) => match[1] ?? `/${match[2]}`).sort();
    const broken: string[] = [];
    for (const [text, translation] of Object.entries(cs)) {
      // Plural forms may leave {count} out ("one player").
      const forms = typeof translation === 'string' ? [translation] : translation;
      const wanted = placeholders(text).filter((name) => typeof translation === 'string' || name !== 'count');
      for (const form of forms) {
        const got = placeholders(form).filter((name) => typeof translation === 'string' || name !== 'count');
        if (JSON.stringify(got) !== JSON.stringify(wanted)) broken.push(`${text} -> ${form}`);
      }
    }
    expect(broken).toEqual([]);
  });

  it('only passes literals to tn() and msg()', () => {
    const dynamic = Object.entries(sources).flatMap(([file, content]) =>
      [...content.matchAll(DYNAMIC)].map((match) => `${file}: ${content.slice(match.index, match.index + 40)}`),
    );
    expect(dynamic).toEqual([]);
  });
});
