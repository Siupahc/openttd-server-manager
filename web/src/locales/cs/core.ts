import type { Messages } from '../../lib/i18n.svelte';

/** Texts of the parts every page shares: formatting, errors, the session, the language itself. */
const messages: Messages = {
  // lib/format.ts
  '{days}d {hours}h {minutes}m': '{days} d {hours} h {minutes} min',
  '{hours}h {minutes}m': '{hours} h {minutes} min',
  '{minutes}m {seconds}s': '{minutes} min {seconds} s',
  '{seconds}s': '{seconds} s',
  'just now': 'právě teď',
  '{minutes}m ago': 'před {minutes} min',
  '{hours}h ago': 'před {hours} h',

  // lib/api.ts
  'The manager did not respond in time': 'Manager včas neodpověděl',
  'Could not reach the manager': 'Manager není dostupný',
  'Request failed with status {status}': 'Požadavek selhal se stavem {status}',
  'The manager returned a non-JSON response': 'Manager vrátil odpověď, která není ve formátu JSON',
  'The upload was interrupted': 'Nahrávání bylo přerušeno',

  // lib/errors.ts: what the manager answers with
  'invalid username or password': 'Neplatné uživatelské jméno nebo heslo',
  'authentication required': 'Je vyžadováno přihlášení',
  'Wrong password.': 'Nesprávné heslo.',
  'Too many attempts. Wait a minute before trying again.': 'Příliš mnoho pokusů. Počkejte minutu a zkuste to znovu.',
  'Too many wrong codes. Wait a few minutes, or use a recovery code.':
    'Příliš mnoho nesprávných kódů. Počkejte několik minut, nebo použijte záložní kód.',
  'too many setup attempts, try again later': 'Příliš mnoho pokusů o nastavení, zkuste to později',
  'invalid setup token; check the manager startup logs for the one-time setup token':
    'Neplatný instalační token. Jednorázový token najdete v logu, který manager vypíše při startu.',
  'an account is already configured': 'Účet je už vytvořen',
  'two-factor code required': 'Je vyžadován kód dvoufázového ověření',
  'internal server error': 'Vnitřní chyba serveru',
  'request body is too large': 'Požadavek je příliš velký',
  'resource not found': 'Nenalezeno',
  'server not found': 'Server nebyl nalezen',
  'server is not running': 'Server neběží',
  'admin connection unavailable': 'Spojení přes admin port není dostupné',
  'the release server could not be reached': 'Server s vydáními není dostupný',
  'the BaNaNaS content service failed or could not be reached': 'Služba BaNaNaS selhala nebo není dostupná',

  // lib/auth.svelte.ts
  'An administrator account already exists. Sign in instead.': 'Účet administrátora už existuje. Přihlaste se.',
  'Sign out not confirmed': 'Odhlášení nebylo potvrzeno',
  'The manager could not be reached, so the session may still be active.':
    'Manager není dostupný, takže relace může být stále aktivní.',
  'Your session has expired. Sign in again.': 'Platnost přihlášení vypršela. Přihlaste se znovu.',

  // lib/theme.svelte.ts
  'Graphite and signal lamps, condensed type, split-flap figures.':
    'Grafit a návěstní světla, zúžené písmo, číslice jako na překlápěcí tabuli.',
  'Warm bevelled panels and pixel type, after the classic game look.':
    'Teplé zkosené panely a pixelové písmo ve stylu klasické hry.',

  // components/AppearanceCard.svelte, components/LanguagePicker.svelte
  Appearance: 'Vzhled',
  'Theme and language of the control panel': 'Motiv a jazyk ovládacího panelu',
  Theme: 'Motiv',
  'The theme is saved in this browser.': 'Motiv se ukládá v tomto prohlížeči.',
  Language: 'Jazyk',
  'Saved with your account. OpenTTD settings use the wording of the game itself.':
    'Ukládá se k vašemu účtu. Nastavení OpenTTD používají znění přímo ze hry.',
  'Language not saved to your account': 'Jazyk se nepodařilo uložit k účtu',

  // components/ServerBehaviorCard.svelte
  'Auto-start when the manager boots': 'Spustit automaticky při startu manageru',
  'The server is launched together with the container.': 'Server se spustí společně s kontejnerem.',
  'Auto-restart on crash': 'Automaticky restartovat po pádu',
  'Brings the server back after an unexpected exit.': 'Po neočekávaném ukončení server znovu spustí.',
  'Public status page': 'Veřejná stavová stránka',
  "Share a read-only page with the server's name, description, address, map, game date, players and companies, without requiring a login. No player IPs or admin controls are exposed.":
    'Sdílejte stránku jen pro čtení s názvem, popisem a adresou serveru, mapou, herním datem, hráči a společnostmi, bez nutnosti přihlášení. IP adresy hráčů ani administrátorské ovládání se nezobrazují.',
  'Could not copy': 'Kopírování se nezdařilo',
  'The status page is at {url}': 'Stavová stránka je na adrese {url}',
  'Link copied': 'Odkaz zkopírován',
  'Server behavior saved': 'Chování serveru uloženo',
  'Server behavior': 'Chování serveru',
  'How the manager treats this server': 'Jak manager s tímto serverem zachází',
  Description: 'Popis',
  'Shown in this control panel and, if enabled, on the public status page. {used} / {limit} bytes.':
    'Zobrazuje se v tomto ovládacím panelu a, je-li povolena, na veřejné stavové stránce. {used} / {limit} bajtů.',
  'Public hostname or IP': 'Veřejný název hostitele nebo IP adresa',
  "Used in Copy invite and the public status page, without port. Leave empty to use the panel's hostname.":
    'Použije se pro kopírování pozvánky a na veřejné stavové stránce, bez portu. Nechte prázdné, pokud se má použít adresa panelu.',
  'Shareable link': 'Odkaz ke sdílení',
  'Copy link': 'Kopírovat odkaz',
  Open: 'Otevřít',
  'Could not save': 'Uložení se nezdařilo',
  Discard: 'Zahodit',
  'Save behavior': 'Uložit chování',

};

export default messages;
