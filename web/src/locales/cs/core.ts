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

  // components/AdminAccessCard.svelte, lib/admin-access.ts
  'Admin port access enabled': 'Přístup k admin portu povolen',
  'Admin port access disabled': 'Přístup k admin portu zakázán',
  'Admin password changed': 'Heslo admin portu změněno',
  'Update every tool that used the old one.': 'Upravte všechny nástroje, které používaly to původní.',
  'Reveal the value and copy it by hand.': 'Zobrazte hodnotu a zkopírujte ji ručně.',
  'Admin port for external tools': 'Admin port pro externí nástroje',
  'Lets a metrics exporter or a bot connect to the admin port of this server':
    'Umožní připojit k admin portu tohoto serveru exportér metrik nebo bota',
  'Share the admin port': 'Sdílet admin port',
  'Shows the admin port and its password to signed-in users. Whoever has them controls the game completely: console, saves, kicks and bans.':
    'Zobrazí přihlášeným uživatelům admin port a jeho heslo. Kdo je má, ovládá hru úplně: konzoli, ukládání, vyhazování i bany.',
  'Admin port': 'Admin port',
  'This is the port inside the container. Publish it in your Docker setup, or put the tool on the same Docker network, before connecting from elsewhere.':
    'Jde o port uvnitř kontejneru. Než se k němu připojíte odjinud, publikujte jej v konfiguraci Dockeru, nebo nástroj připojte do stejné sítě Dockeru.',
  Password: 'Heslo',
  Hide: 'Skrýt',
  Reveal: 'Zobrazit',
  Copy: 'Kopírovat',
  'Show the credentials': 'Zobrazit přístupové údaje',
  'Environment for openttd-metrics': 'Proměnné prostředí pro openttd-metrics',
  'For <link>openttd-metrics</link>, which sends the statistics of the game to InfluxDB and Grafana. <code>OTTD_HOST</code> has to be an address the tool reaches this container at; <code>OTTD_SAVE_DIR</code> is only read if the data directory is mounted into the tool too.':
    'Pro <link>openttd-metrics</link>, které posílá statistiky hry do InfluxDB a Grafany. <code>OTTD_HOST</code> musí být adresa, na které nástroj tento kontejner dosáhne; <code>OTTD_SAVE_DIR</code> se čte jen tehdy, když je datový adresář připojen i do nástroje.',
  'Stop the server to change the password: OpenTTD only reads it when it starts.':
    'Chcete-li heslo změnit, zastavte server: OpenTTD jej načítá jen při startu.',
  'A new password locks out every tool that has the current one.':
    'Nové heslo odřízne všechny nástroje, které mají to stávající.',
  'Change the password': 'Změnit heslo',
  'While this is off, the password of the admin port stays with the manager. Switching it off later does not take the password back from tools that already have it: change the password for that.':
    'Dokud je vypnuto, heslo admin portu zůstává jen u manageru. Pozdější vypnutí heslo nástrojům, které jej už mají, neodebere: k tomu heslo změňte.',
  'Admin port access failed': 'Přístup k admin portu selhal',
  'Change the admin password?': 'Změnit heslo admin portu?',
  'The manager makes a new random password. Every tool that connects with the current one stops working until it is given the new one.':
    'Manager vytvoří nové náhodné heslo. Všechny nástroje, které se připojují tím stávajícím, přestanou fungovat, dokud nedostanou nové.',
};

export default messages;
