import type { Messages } from '../../lib/i18n.svelte';

/**
 * Creating a server, map generation and the summary of a server's configuration.
 *
 * The vocabulary of the map generation is the one of OpenTTD's Czech translation
 * (`src/lang/czech.txt`: `STR_MAPGEN_*`, `STR_CLIMATE_*`, `STR_TERRAIN_TYPE_*`, …).
 */
const messages: Messages = {
  // lib/server-meta.ts: visibility
  'Local (LAN or direct IP only)': 'Místní (jen LAN nebo přímá IP adresa)',
  'Invite only (join with an invite code)': 'Pouze pozvánky (připojení pomocí kódu pozvánky)',
  'Public (listed in the server browser)': 'Veřejný (uvedený v seznamu serverů)',
  local: 'místní',
  'invite-only': 'pouze pozvánky',
  public: 'veřejný',
  unknown: 'neznámá',

  // lib/server-meta.ts: climates
  Temperate: 'Krajina mírného pásma',
  Arctic: 'Subarktická krajina',
  Tropic: 'Subtropická krajina',
  Toyland: 'Země hraček',

  // lib/server-meta.ts: town names
  'English (Original)': 'Anglická (původní)',
  French: 'Francouzská',
  German: 'Německá',
  'English (Additional)': 'Anglická (další)',
  'Latin-American': 'Latinskoamerická',
  Silly: 'Anglická (legrační)',
  Swedish: 'Švédská',
  Dutch: 'Holandská',
  Finnish: 'Finská',
  Polish: 'Polská',
  Slovak: 'Slovenská',
  Norwegian: 'Norská',
  Hungarian: 'Maďarská',
  Austrian: 'Rakouská',
  Romanian: 'Rumunská',
  Czech: 'Česká',
  Swiss: 'Švýcarská',
  Danish: 'Dánská',
  Turkish: 'Turecká',
  Italian: 'Italská',
  Catalan: 'Katalánská',

  // lib/server-meta.ts: terrain
  'Very flat': 'Velmi plochá',
  Flat: 'Plochá',
  Hilly: 'Kopcovitá',
  Mountainous: 'Hornatá',
  Alpinist: 'Alpské',
  'Custom height': 'Vlastní výška',
  'Very smooth': 'Velmi rovná',
  Smooth: 'Rovná',
  Rough: 'Členitá',
  'Very rough': 'Velmi členitá',

  // lib/server-meta.ts: amounts. One English text has one translation, so these
  // follow the numbers of towns and industries ("Množství …: nízké").
  None: 'Žádné',
  'Very low': 'Velmi nízké',
  Low: 'Nízké',
  Medium: 'Střední',
  Normal: 'Střední',
  High: 'Vysoké',
  'Very high': 'Velmi vysoké',
  Custom: 'Vlastní',
  'Funding only': 'Pouze dotace',
  Minimal: 'Nejmenší',
  Few: 'Pár',
  Many: 'Mnoho',
  'Very many': 'Velmi mnoho',
  'Extremely many': 'Extrémně mnoho',

  // lib/server-meta.ts: map edges
  'North-West': 'Severozápad',
  'North-East': 'Severovýchod',
  'South-West': 'Jihozápad',
  'South-East': 'Jihovýchod',

  // lib/server-meta.ts: map size
  '{count} tiles': '{count} políček',
  '{count}M tiles': '{count}M políček',

  // lib/server-meta.ts: autosave
  'Monthly (every 10 minutes)': 'Měsíčně (každých 10 minut)',
  'Quarterly (every 30 minutes)': 'Čtvrtletně (každých 30 minut)',
  'Half year (every 60 minutes)': 'Pololetně (každých 60 minut)',
  'Yearly (every 120 minutes)': 'Ročně (každých 120 minut)',
  Off: 'Vypnuto',
  'Every {count} minute': ['Každou minutu', 'Každé {count} minuty', 'Každých {count} minut'],

  // lib/server-meta.ts: state of a server
  Running: 'Běží',
  Starting: 'Spouští se',
  Stopping: 'Zastavuje se',
  Stopped: 'Zastaveno',
  Crashed: 'Spadl',
  'Was running': 'Naposledy běžel',
  'Was starting': 'Naposledy se spouštěl',
  'Was stopping': 'Naposledy se zastavoval',
  'Was stopped': 'Naposledy zastaven',
  'Was crashed': 'Naposledy spadl',
  'Was {state}': 'Naposledy: {state}',
  'The server is starting…': 'Server se spouští…',
  'The server is stopping…': 'Server se zastavuje…',
  'The server is not running.': 'Server neběží.',
  'Waiting for the Admin Port connection…': 'Čeká se na připojení k admin portu…',

  // lib/server-meta.ts: what a server starts with, companies
  'New random map': 'Nová náhodná mapa',
  'Latest autosave (falls back to {save})': 'Poslední automatické uložení (jinak {save})',
  'Latest autosave (falls back to new map)': 'Poslední automatické uložení (jinak nová mapa)',
  Spectator: 'Divák',
  Joining: 'Připojuje se',
  'Company #{number}': 'Společnost č. {number}',
  Unknown: 'Neznámo',

  // pages/CreateServer.svelte: validation
  '0 assigns the first free port in {range}.': '0 přidělí první volný port z rozsahu {range}.',
  '0 assigns a free port.': '0 přidělí volný port.',
  'Outside the configured range {range}: make sure this port is published.':
    'Mimo nastavený rozsah {range}: ujistěte se, že je tento port zveřejněn.',
  'Configured range: {range}.': 'Nastavený rozsah: {range}.',
  'Port the game listens on.': 'Port, na kterém hra naslouchá.',
  'Enter a whole number from {min} to {max}.': 'Zadejte celé číslo od {min} do {max}.',
  'Use at most {limit} bytes.': 'Použijte nejvýše {limit} bajtů.',
  'OpenTTD reads “*” as no password.': 'OpenTTD chápe „*“ jako žádné heslo.',
  'A name is required.': 'Zadejte název.',
  'Already used by “{name}”.': 'Už ho používá „{name}“.',
  'Width and height together are limited to 2^{bits} tiles (256M): pick a smaller height or width.':
    'Šířka a výška jsou dohromady omezeny na 2^{bits} políček (256M): zvolte menší výšku nebo šířku.',
  'This version is not installed any more.': 'Tato verze už není nainstalována.',
  'Server created': 'Server vytvořen',

  // pages/CreateServer.svelte: general
  Dashboard: 'Přehled',
  General: 'Obecné',
  'How the server presents itself': 'Jak se server prezentuje',
  Name: 'Název',
  '{used} / {limit} bytes': '{used} / {limit} bajtů',
  'My transport empire': 'Moje dopravní impérium',
  Description: 'Popis',
  'Shown in this control panel and on the public status page, if you enable it later.':
    'Zobrazuje se v tomto ovládacím panelu a na veřejné stavové stránce, pokud ji později povolíte.',
  Visibility: 'Viditelnost',
  'Public servers must be reachable from the internet on their game port.':
    'Veřejné servery musí být na svém herním portu dostupné z internetu.',
  'OpenTTD version': 'Verze OpenTTD',
  'Could not list the installed versions: {error}': 'Nainstalované verze se nepodařilo načíst: {error}',
  'Loading the installed versions…': 'Načítají se nainstalované verze…',
  '{version} (not installed)': '{version} (není nainstalována)',
  "JGR's Patch Pack: bigger maps and more settings": "JGR's Patch Pack: větší mapy a více nastavení",
  'Vanilla OpenTTD': 'Vanilla OpenTTD',
  'Install more versions': 'Nainstalovat další verze',
  '(opens in a new tab)': '(otevře se na nové kartě)',
  'Server password': 'Heslo serveru',
  'Required to join. At most {limit} bytes.': 'Vyžaduje se při připojení. Nejvýše {limit} bajtů.',
  'RCON password': 'Heslo RCON',
  'Lets players administer the server in game.': 'Umožní hráčům spravovat server přímo ze hry.',

  // pages/CreateServer.svelte: network and limits
  'Network & limits': 'Síť a limity',
  'Game port': 'Herní port',
  'Max clients': 'Nejvyšší počet hráčů',
  '{min} to {max}.': '{min} až {max}.',
  'Max companies': 'Maximální počet společností',
  'Min active clients': 'Nejnižší počet aktivních hráčů',
  'The game auto-pauses while fewer players are connected. 0 never pauses.':
    'Dokud je připojeno méně hráčů, hra se automaticky pozastaví. Při hodnotě 0 se nepozastaví nikdy.',

  // pages/CreateServer.svelte: world generation
  'World generation': 'Tvorba krajiny',
  'Used when a new map is generated': 'Použije se při vytváření nové mapy',
  Climate: 'Klima',
  'Starting year': 'Počáteční rok',
  'Map width': 'Šířka mapy',
  'Tiles.': 'V políčkách.',
  'Map height': 'Výška mapy',
  'Very large maps need a lot of memory and CPU.': 'Velmi velké mapy potřebují hodně paměti a výkonu procesoru.',
  'Large map: {size}': 'Velká mapa: {size}',
  '{width}×{height} tiles needs a lot of RAM (up to 3 GiB or more at 256M tiles) and makes generating and saving the map much slower. Consider the <code>zstd</code> savegame compression under Autosave settings.':
    'Mapa {width}×{height} políček potřebuje hodně paměti RAM (při 256M políček až 3 GiB i více) a její vytváření a ukládání je mnohem pomalejší. Zvažte kompresi uložených her <code>zstd</code> v nastavení automatického ukládání.',
  'Terrain type': 'Typ krajiny',
  'Town names': 'Názvy měst',
  'Style of town names generated on new maps.': 'Styl názvů měst vytvářených na nových mapách.',
  'Custom max terrain height': 'Vlastní maximální výška terénu',
  'Maximum height level (1 to 255).': 'Maximální úroveň výšky (1 až 255).',
  'Variety distribution': 'Rozmanitost terénu',
  'No. of towns': 'Množství měst',
  'Custom town count': 'Vlastní počet měst',
  '1 to 5,000 towns.': '1 až 5 000 měst.',
  Smoothness: 'Členitost krajiny',
  'No. of industries': 'Množství průmyslu',
  'Custom industry count': 'Vlastní počet průmyslových podniků',
  '1 to 64,000 industries.': '1 až 64 000 průmyslových podniků.',
  Rivers: 'Řeky',
  'Sea level': 'Četnost jezer',
  'Custom sea level (%)': 'Vlastní četnost jezer (%)',
  'Percentage of map covered by sea (1 to 90).': 'Podíl mapy pokrytý mořem v procentech (1 až 90).',
  'Map edges': 'Okraje mapy',
  'Each edge is randomly chosen between water and freeform land.':
    'U každého okraje se náhodně zvolí voda, nebo terén.',
  'Click any edge below to toggle between Water and Freeform (land).':
    'Kliknutím na kterýkoli okraj níže přepnete mezi vodou a terénem (pevninou).',
  Manual: 'Ruční',
  Random: 'Náhodně',
  Water: 'Voda',
  Freeform: 'Terén',
  Autosave: 'Automatické uložení',
  'Intervals are in real time.': 'Intervaly jsou ve skutečném čase.',

  // pages/CreateServer.svelte: lifecycle and submitting
  Lifecycle: 'Běh serveru',
  'Always resume latest autosave on start': 'Při spuštění vždy pokračovat z posledního automatického uložení',
  'Resumes the newest autosave (including the save taken on stop/shutdown), or generates a new map when none exists yet.':
    'Pokračuje z nejnovějšího automatického uložení (včetně toho, které vzniká při zastavení nebo vypnutí), nebo vytvoří novou mapu, pokud zatím žádné neexistuje.',
  'Auto-start when the manager boots': 'Spustit automaticky při startu manageru',
  'The server is launched together with the container.': 'Server se spustí společně s kontejnerem.',
  'Auto-restart on crash': 'Automaticky restartovat po pádu',
  'Brings the server back after an unexpected exit.': 'Po neočekávaném ukončení server znovu spustí.',
  'The server could not be created': 'Server se nepodařilo vytvořit',
  'Fix the highlighted fields to continue.': 'Abyste mohli pokračovat, opravte zvýrazněná pole.',
  Cancel: 'Zrušit',
  'Creating…': 'Vytváří se…',
  'Create Server': 'Vytvořit server',

  // components/NewGameSettingsCard.svelte
  All: 'Vše',
  'steps of {value}': 'po krocích {value}',
  'Default: {value}': 'Výchozí: {value}',
  'Locked game rules': 'Zamčená pravidla hry',
  'Settings that cannot be changed once the map has started. Leave at default or customize before creating the server.':
    'Nastavení, která po spuštění mapy už nelze změnit. Ponechte výchozí hodnoty, nebo je upravte před vytvořením serveru.',
  'Loading game rules…': 'Načítají se pravidla hry…',
  'Could not load locked game rules': 'Zamčená pravidla hry se nepodařilo načíst',
  Retry: 'Zkusit znovu',
  '{count} rule, at its default': [
    '{count} pravidlo, s výchozí hodnotou',
    '{count} pravidla, všechna s výchozí hodnotou',
    '{count} pravidel, všechna s výchozí hodnotou',
  ],
  '{count} rule, {changed} changed': [
    '{count} pravidlo, změněno: {changed}',
    '{count} pravidla, změněno: {changed}',
    '{count} pravidel, změněno: {changed}',
  ],
  'Search locked game rules': 'Hledat v zamčených pravidlech hry',
  'Search locked rules…': 'Hledat v zamčených pravidlech…',
  'JGRPP only ({count})': 'Jen JGRPP ({count})',
  'Modified ({count})': 'Změněná ({count})',
  'Reset all': 'Vrátit vše na výchozí',
  'Locked rule category': 'Kategorie zamčených pravidel',
  '{count} invalid value: {names}.': [
    '{count} neplatná hodnota: {names}.',
    '{count} neplatné hodnoty: {names}.',
    '{count} neplatných hodnot: {names}.',
  ],
  'No locked rule matches these filters.': 'Těmto filtrům neodpovídá žádné zamčené pravidlo.',
  'Reset filters': 'Zrušit filtry',
  "This setting only exists in JGR's Patch Pack": "Toto nastavení má jen JGR's Patch Pack",
  Modified: 'Změněno',
  On: 'Zapnuto',
  'Reset {name} to default': 'Vrátit {name} na výchozí hodnotu',
  'Reset to default': 'Vrátit na výchozí hodnotu',

  // components/ConfigCard.svelte
  'Turn on to pause automatically when no players are active.':
    'Zapněte, aby se hra automaticky pozastavila, když není aktivní žádný hráč.',
  'Pauses when 0 players are active in companies.': 'Pozastaví se, když ve společnostech není aktivní žádný hráč.',
  'Pauses below {count} active players. Turning it off sets it to 0.':
    'Pozastaví se, když je aktivních hráčů méně než {count}. Vypnutím se hodnota nastaví na 0.',
  'Auto-pause saved, but not applied yet': 'Automatické pozastavení uloženo, ale zatím se neprojevilo',
  'Auto-pause enabled': 'Automatické pozastavení zapnuto',
  'Auto-pause disabled': 'Automatické pozastavení vypnuto',
  'Could not change auto-pause': 'Automatické pozastavení se nepodařilo změnit',
  Yes: 'Ano',
  No: 'Ne',
  Set: 'Nastaveno',
  '0 (never pauses)': '0 (nikdy se nepozastaví)',
  'Map size': 'Velikost mapy',
  Landscape: 'Klima',
  'Startup save': 'Startovní uložená hra',
  'None (new random map)': 'Žádná (nová náhodná mapa)',
  'Resume latest autosave': 'Pokračovat z posledního automatického uložení',
  'Start with manager': 'Spustit s managerem',
  'Restart on crash': 'Restartovat po pádu',
  Created: 'Vytvořeno',
  Configuration: 'Konfigurace',
  'Overview and quick toggles': 'Přehled a rychlé přepínače',
  'Auto-pause when empty': 'Automaticky pozastavit prázdný server',
  'Change the rest in the Settings and Savegames tabs.': 'Ostatní změníte na kartách Nastavení a Uložené hry.',

  // components/StartupPolicyCard.svelte
  'Could not change the startup policy': 'Způsob spouštění se nepodařilo změnit',
  'Startup policy': 'Způsob spouštění',
  'What the server runs when it starts': 'Co server po spuštění načte',
  'The startup save below is only used while there is no autosave.':
    'Startovní uložená hra uvedená níže se použije, jen dokud neexistuje žádné automatické uložení.',
  'The latest autosave will be resumed': 'Bude se pokračovat z posledního automatického uložení',
  'Latest autosave resume turned off': 'Pokračování z posledního automatického uložení vypnuto',
  'Next start': 'Příští spuštění',
  'Startup save cleared': 'Startovní uložená hra zrušena',
  'Use new map': 'Použít novou mapu',
  'The startup save {file} is not in the list any more.': 'Startovní uložená hra {file} už v seznamu není.',

  // components/ServerVersionCard.svelte
  'Restart the server to switch.': 'Změna se projeví po restartu serveru.',
  'The guided settings now follow the new version.': 'Průvodce nastavením se teď řídí novou verzí.',
  'OpenTTD version saved': 'Verze OpenTTD uložena',
  'The release this server runs': 'Vydání, které na tomto serveru běží',
  Vanilla: 'Vanilla',
  Discard: 'Zahodit',
  'Save version': 'Uložit verzi',
  '{version} is not installed. Install it again or pick another version.':
    'Verze {version} není nainstalována. Nainstalujte ji znovu, nebo vyberte jinou verzi.',
  'Savegames made by a newer release cannot be loaded by an older one.':
    'Uložené hry z novějšího vydání nelze ve starším načíst.',
  'Manage versions': 'Spravovat verze',
  'Switching from JGRPP to Vanilla OpenTTD': 'Přechod z JGRPP na Vanilla OpenTTD',
  'Savegames created by JGRPP cannot be loaded by Vanilla OpenTTD. Also clear any JGRPP-only startup save.':
    'Uložené hry vytvořené v JGRPP nelze ve Vanilla OpenTTD načíst. Zrušte také startovní uloženou hru, pokud je určena jen pro JGRPP.',
  'The guided settings will update to match {version} once saved. Settings it does not have stay in the configuration files, without effect.':
    'Po uložení se průvodce nastavením přizpůsobí verzi {version}. Nastavení, která tato verze nemá, zůstanou v konfiguračních souborech bez účinku.',
  'Could not list the installed versions': 'Nainstalované verze se nepodařilo načíst',
  'Could not save': 'Uložení se nezdařilo',

  // components/VersionOptions.svelte
  '{version} (bundled)': '{version} (přibalená)',

  // components/OutdatedNotice.svelte
  'Your edits are kept. Reloading discards them.': 'Vaše úpravy zůstávají zachovány. Opětovným načtením o ně přijdete.',
  Reload: 'Načíst znovu',

  // components/PortBadge.svelte
  'Could not copy': 'Kopírování se nezdařilo',
  'The server address is {address}': 'Adresa serveru je {address}',
  'Copy {address}': 'Kopírovat {address}',
  'Game port {port}, copy server address': 'Herní port {port}, kopírovat adresu serveru',
  'Address copied': 'Adresa zkopírována',

  // components/RuntimeBadge.svelte
  'OpenTTD runtime: {version}': 'Běhové prostředí OpenTTD: {version}',
};

export default messages;
