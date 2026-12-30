# Translations

The UI is written in English and translated with `src/lib/i18n.svelte.ts`. The
English text itself is the key, so components stay readable and a missing
translation simply shows English.

```svelte
<script lang="ts">
  import { msg, rich, t, tn } from '../lib/i18n.svelte';

  // Top level constants are only marked, and translated where they are shown.
  const TABS = [{ id: 'saves', label: msg('Savegames') }];
</script>

<h2>{t('Server behavior')}</h2>
<p>{t('{used} / {limit} bytes.', { used, limit })}</p>
<p>{tn('{count} player', '{count} players', players.length)}</p>
{#each TABS as tab (tab.id)}<button>{t(tab.label)}</button>{/each}
```

## Rules

- **Every text a user can read goes through `t()`**: text nodes, `title`,
  `aria-label`, `placeholder`, `alt`, toasts, confirmation dialogs, validation
  and error messages built in the frontend.
- **Arguments are plain string literals** (`'…'`, `"…"` or a template literal
  without `${}`), so that `src/locales/translations.test.ts` can find them. Values go
  in `{name}` placeholders: `t('Delete {name}?', { name })`, never string
  concatenation or `${}`.
- **Whole sentences, not fragments.** Word order differs between languages, so
  do not glue translated pieces together.
- **Never call `t()` at the top level of a module** or of a component's
  `<script>` outside `$derived`: the text would not follow a language switch.
  Mark constants with `msg()` and call `t()` on them in the markup, or build
  the value in a `$derived`. Inside functions that run while rendering, `t()`
  is fine.
- **Numbers that change the wording use `tn(one, other, count)`.** The singular
  is the key; Czech gives three forms `[one, few, other]` (1, 2 to 4, 0 and 5+).
- **Markup inside a sentence uses `rich()`**: name the pieces and render them in
  an `{#each}`, so that the translation decides their order:

  ```svelte
  {#each rich(t('Copy the <token>setup token</token> printed by {command}.')) as part, index (index)}
    {#if part.slot === 'token'}<strong>{part.text}</strong>
    {:else if part.slot === 'command'}<code>docker compose logs</code>
    {:else}{part.text}{/if}
  {/each}
  ```

- **Not translated**: data that comes from OpenTTD or the user (server names,
  chat, console output, file names, company and player names), identifiers
  (`openttd.cfg`, setting IDs, URLs, commands), and brand names (OpenTTD,
  NewGRF, BaNaNaS, JGRPP, Discord, Slack).
- Dates and numbers follow the language through `src/lib/format.ts`; use
  `i18n.tag` for an `Intl` formatter of your own.
- Names, descriptions and options of the OpenTTD settings are translated by the
  backend (`internal/openttd/settings/locales/`), from OpenTTD's own language
  files.

## Adding a text

Write it in English in the component, then add its translation to the file of
the matching area in `src/locales/cs/`. `npm test` fails while a text of the UI
has no Czech translation, or a translation is no longer used.

## Czech glossary

Follow the wording of OpenTTD's Czech translation.

| English | Czech |
|---|---|
| server | server |
| savegame, save | uložená hra |
| scenario | scénář |
| autosave | automatické uložení |
| company | společnost |
| player, client | hráč, klient |
| spectator | divák |
| map | mapa |
| town / industry | město / průmysl |
| vehicle / train / road vehicle / ship / aircraft | vozidlo / vlak / silniční vozidlo / loď / letadlo |
| station | stanice |
| loan / income / profit / company value | půjčka / příjem / zisk / hodnota společnosti |
| settings | nastavení |
| backup / restore | záloha / obnovit |
| kick / ban | vyhodit / zablokovat (ban) |
| start / stop / restart | spustit / zastavit / restartovat |
| running / stopped / crashed | běží / zastaveno / spadl |
| pause / unpause | pozastavit / pokračovat |
| dashboard | přehled |
| webhook | webhook |
| console | konzole |
| two-factor authentication | dvoufázové ověření |
| recovery code | záložní kód |
| sign in / sign out | přihlásit se / odhlásit se |
| invite code | kód pozvánky |
| the manager (this application) | manager (ne „správce“) |
| administrator (account) | administrátor |
| admin port | admin port |
| admin port | admin port |

Address the user formally in the plural (*vykání*: „Zadejte heslo“), keep
buttons short and in the infinitive (*Uložit*, *Zrušit*, *Smazat*).
