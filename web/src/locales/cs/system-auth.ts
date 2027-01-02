import type { Messages } from '../../lib/i18n.svelte';

const messages: Messages = {
  // pages/Login.svelte
  'Invalid username or password.': 'Neplatné uživatelské jméno nebo heslo.',
  'Enter your username and password.': 'Zadejte uživatelské jméno a heslo.',
  'Enter the code.': 'Zadejte kód.',
  'Two-factor authentication': 'Dvoufázové ověření',
  'Sign in': 'Přihlásit se',
  'One more step to sign in as {username}.': 'Zbývá poslední krok k přihlášení jako {username}.',
  'Manage your OpenTTD dedicated servers.': 'Spravujte své dedikované servery OpenTTD.',
  Username: 'Uživatelské jméno',
  Password: 'Heslo',
  'Signing in…': 'Přihlašování…',
  Back: 'Zpět',

  // pages/Setup.svelte
  'Enter the one-time setup token from the container logs.': 'Zadejte jednorázový instalační token z logů kontejneru.',
  'Use 3 to 64 characters.': 'Použijte 3 až 64 znaků.',
  'Only letters, digits, “.”, “_” and “-” are allowed.': 'Povolena jsou jen písmena, číslice a znaky „.“, „_“ a „-“.',
  'Use at least 8 characters.': 'Použijte alespoň 8 znaků.',
  'Use at most 128 bytes.': 'Použijte nejvýše 128 bajtů.',
  'The passwords do not match.': 'Hesla se neshodují.',
  'Create admin account': 'Vytvoření účtu administrátora',
  'This account controls every server on this manager.': 'Tento účet ovládá všechny servery v tomto manageru.',
  'Setup token': 'Instalační token',
  'Printed in the manager startup logs ({command}).': 'Najdete jej v logech ze spuštění manageru ({command}).',
  'Paste the one-time token from logs': 'Vložte jednorázový token z logů',
  '3–64 characters: letters, digits, . _ -': '3–64 znaků: písmena, číslice, . _ -',
  'At least 8 characters.': 'Alespoň 8 znaků.',
  'Confirm password': 'Potvrzení hesla',
  'Creating account…': 'Vytváření účtu…',
  'Create account': 'Vytvořit účet',
  'Protect your account': 'Zabezpečte svůj účet',
  'Two-factor authentication asks for a code from your phone when you sign in.':
    'Dvoufázové ověření po vás při přihlášení vyžaduje kód z telefonu.',
  'This account controls every server. With an authenticator app, a leaked or guessed password is not enough to take it over.':
    'Tento účet ovládá všechny servery. S ověřovací aplikací nestačí k jeho převzetí uniklé ani uhodnuté heslo.',
  'It takes a minute.': 'Zabere to minutu.',
  'Set up two-factor': 'Nastavit dvoufázové ověření',
  'Skip for now': 'Prozatím přeskočit',

  // components/TwoFactorSetup.svelte
  'Enter your password.': 'Zadejte heslo.',
  'Enter the code your app shows.': 'Zadejte kód, který ukazuje vaše aplikace.',
  'This key is no longer valid. Remove it from your app and start again.':
    'Tento klíč už není platný. Odeberte jej z aplikace a začněte znovu.',
  'QR code for your authenticator app': 'QR kód pro vaši ověřovací aplikaci',
  'Scan this with an authenticator app, such as Google Authenticator, Authy, Aegis or a password manager.':
    'Naskenujte jej ověřovací aplikací, například Google Authenticator, Authy či Aegis, nebo správcem hesel.',
  'Cannot scan it? Enter this key, as a time-based one:':
    'Nejde vám kód naskenovat? Zadejte tento klíč a jako typ zvolte „podle času“:',
  'Confirm that it is you.': 'Potvrďte, že jste to vy.',
  'Turn on': 'Zapnout',
  Continue: 'Pokračovat',
  Cancel: 'Zrušit',

  // components/TwoFactorCard.svelte
  'Enter your password and a code.': 'Zadejte heslo a kód.',
  'Two-factor authentication turned off': 'Dvoufázové ověření vypnuto',
  'Two-factor authentication turned on': 'Dvoufázové ověření zapnuto',
  'A code from your phone, on top of your password': 'Kód z telefonu navíc k heslu',
  On: 'Zapnuto',
  Off: 'Vypnuto',
  'Your password alone will be enough to sign in, and your recovery codes stop working.':
    'K přihlášení bude stačit samotné heslo a vaše záložní kódy přestanou platit.',
  'You get ten new recovery codes, and the ones you have stop working.':
    'Dostanete deset nových záložních kódů a ty stávající přestanou platit.',
  'Turn off': 'Vypnout',
  'Generate new codes': 'Vygenerovat nové kódy',
  'Signing in takes your password and a code from your authenticator app.':
    'K přihlášení potřebujete heslo a kód z ověřovací aplikace.',
  'You have <strong>{count}</strong> unused recovery code.': [
    'Máte <strong>{count}</strong> nepoužitý záložní kód.',
    'Máte <strong>{count}</strong> nepoužité záložní kódy.',
    'Máte <strong>{count}</strong> nepoužitých záložních kódů.',
  ],
  'Generate new recovery codes before you run out: they are how you get back in without your device.':
    'Vygenerujte si nové záložní kódy dřív, než vám dojdou: jen díky nim se přihlásíte i bez svého zařízení.',
  'New recovery codes': 'Nové záložní kódy',

  // components/TwoFactorBanner.svelte
  'Your account is protected by a password only. Add a code from your phone to keep others out.':
    'Váš účet chrání pouze heslo. Přidejte kód z telefonu, ať se do něj nedostane nikdo cizí.',
  'Dismiss the two-factor notice': 'Skrýt upozornění na dvoufázové ověření',
  Dismiss: 'Skrýt',

  // components/RecoveryCodes.svelte
  'Recovery codes copied': 'Záložní kódy zkopírovány',
  'Could not copy': 'Kopírování se nezdařilo',
  'Select the codes and copy them by hand.': 'Označte kódy a zkopírujte je ručně.',
  'OpenTTD Server Manager recovery codes': 'Záložní kódy pro OpenTTD Server Manager',
  'Each code works once.': 'Každý kód lze použít jen jednou.',
  'Save your recovery codes': 'Uložte si záložní kódy',
  'Each one signs you in once if you lose your device. They are not shown again, so keep them somewhere safe, away from that device.':
    'Každým z nich se můžete jednou přihlásit, pokud přijdete o své zařízení. Znovu se už nezobrazí, proto si je uložte na bezpečné místo mimo toto zařízení.',
  Copy: 'Kopírovat',
  Download: 'Stáhnout',
  'I saved these codes': 'Kódy mám uložené',
  Done: 'Hotovo',

  // components/CodeInput.svelte
  'Recovery code': 'Záložní kód',
  'Authentication code': 'Ověřovací kód',
  'One of the codes you saved. Each works once.': 'Jeden z kódů, které jste si uložili. Každý lze použít jen jednou.',
  'The 6-digit code your authenticator app shows.': 'Šestimístný kód, který ukazuje vaše ověřovací aplikace.',
  'Use the authenticator app': 'Použít ověřovací aplikaci',
  'Lost your device? Use a recovery code': 'Nemáte své zařízení? Použijte záložní kód',

  // components/PasswordInput.svelte
  'Hide password': 'Skrýt heslo',
  'Show password': 'Zobrazit heslo',

  // lib/status.ts
  Live: 'Živě',
  Connecting: 'Připojování',
  Reconnecting: 'Opětovné připojování',
  Offline: 'Offline',
  Unknown: 'Neznámo',
  'Checking…': 'Zjišťuje se…',
  Available: 'Dostupné',
  'Not found': 'Nenalezeno',

  // pages/System.svelte
  'System info refreshed': 'Informace o systému byly načteny znovu',
  'Refresh failed': 'Načtení se nezdařilo',
  'Manager version': 'Verze manageru',
  'Go version': 'Verze Go',
  'OS / architecture': 'OS / architektura',
  'OpenTTD binary': 'Spustitelný soubor OpenTTD',
  'OpenTTD version': 'Verze OpenTTD',
  'Not detected': 'Nezjištěno',
  'Game port range': 'Rozsah herních portů',
  '{start}–{end} ({count} port)': [
    '{start}–{end} ({count} port)',
    '{start}–{end} ({count} porty)',
    '{start}–{end} ({count} portů)',
  ],
  'Data directory': 'Datový adresář',
  Uptime: 'Doba běhu',
  'Fetched at': 'Načteno',
  Endpoint: 'Koncový bod',
  'Backend version': 'Verze backendu',
  'Server time at hello': 'Čas serveru při navázání spojení',
  'Last event': 'Poslední událost',
  Latency: 'Odezva',
  'Last pong': 'Poslední pong',
  '{time} (server: {timestamp})': '{time} (server: {timestamp})',
  Reconnection: 'Opětovné připojení',
  Idle: 'Neprobíhá',
  'Attempt {attempt}, in progress': 'Pokus {attempt}, probíhá',
  'Attempt {attempt}, after a {seconds}s backoff': 'Pokus {attempt}, po prodlevě {seconds} s',
  Runtime: 'Běhové prostředí',
  'The manager and the OpenTTD build it uses by default': 'Manager a sestavení OpenTTD, které používá jako výchozí',
  'OpenTTD: {status}': 'OpenTTD: {status}',
  Refresh: 'Načíst znovu',
  'Showing the last known values.': 'Zobrazeny jsou poslední známé hodnoty.',
  'Loading system information…': 'Načítání informací o systému…',
  'System information is unavailable.': 'Informace o systému nejsou dostupné.',
  'Live connection': 'Živé připojení',
  'Pushes server states, logs and players to this page': 'Posílá na tuto stránku stavy serverů, logy a hráče',
  Connect: 'Připojit',
  Disconnect: 'Odpojit',

  // components/ManagerUpdateCard.svelte
  'Update available': 'Dostupná aktualizace',
  'Checks disabled': 'Kontroly vypnuty',
  'Check failed': 'Kontrola selhala',
  'Up to date': 'Aktuální',
  'Not checked yet': 'Zatím nezkontrolováno',
  'Current version': 'Současná verze',
  'Latest release': 'Nejnovější vydání',
  Published: 'Vydáno',
  'Last checked': 'Naposledy zkontrolováno',
  Never: 'Nikdy',
  'Update check failed': 'Kontrola aktualizací selhala',
  'The manager is up to date': 'Manager je aktuální',
  'Manager Updates': 'Aktualizace manageru',
  'Releases of this control panel': 'Vydání tohoto ovládacího panelu',
  'Check now': 'Zkontrolovat nyní',
  'The last check failed': 'Poslední kontrola selhala',
  'Update checks are disabled on this manager.': 'Kontroly aktualizací jsou v tomto manageru vypnuté.',
  'View the release on GitHub': 'Zobrazit vydání na GitHubu',
  'Release notes': 'Poznámky k vydání',
  'To upgrade a Docker deployment, run next to your {file}:':
    'Nasazení v Dockeru aktualizujete tímto příkazem, spuštěným vedle souboru {file}:',
  'Loading the update status…': 'Načítání stavu aktualizací…',
  'The update status is unavailable.': 'Stav aktualizací není dostupný.',

  // components/UpdateBanner.svelte
  'New version available: {version}': 'Je dostupná nová verze: {version}',
  '(current: {version})': '(současná: {version})',
  'GitHub release': 'Vydání na GitHubu',
  'Dismiss the update notice': 'Skrýt upozornění na aktualizaci',

  // lib/versions.svelte.ts
  Default: 'Výchozí',
  'Default ({version})': 'Výchozí ({version})',
  '{version} installed': 'Verze {version} je nainstalována',
  'Could not install {version}': 'Verzi {version} se nepodařilo nainstalovat',

  // components/OpenTTDVersionsCard.svelte
  'Bundled in image': 'Přibaleno v obrazu',
  'Default binary': 'Výchozí spustitelný soubor',
  '{version} deleted': 'Verze {version} byla smazána',
  'Could not delete {version}': 'Verzi {version} se nepodařilo smazat',
  'OpenTTD Versions': 'Verze OpenTTD',
  'Install other releases, vanilla or JGRPP, and pin servers to them':
    'Nainstalujte další vydání, vanilla i JGRPP, a připněte k nim servery',
  'Check releases': 'Zkontrolovat vydání',
  'The versions may be out of date': 'Seznam verzí může být zastaralý',
  'Could not load the versions': 'Verze se nepodařilo načíst',
  Retry: 'Zkusit znovu',
  'Loading versions…': 'Načítání verzí…',
  'The versions are not available.': 'Verze nejsou k dispozici.',
  'OpenTTD flavor': 'Varianta OpenTTD',
  'Latest stable': 'Nejnovější stabilní',
  'Latest testing': 'Nejnovější testovací',
  'Downloads are not supported on this platform': 'Stahování není na této platformě podporováno',
  'Automatic downloads, of both Vanilla OpenTTD and JGRPP, need {amd64} or {arm64}; releases cannot be installed on {platform}. Servers run the default binary.':
    'Automatické stahování, jak Vanilla OpenTTD, tak JGRPP, vyžaduje {amd64} nebo {arm64}; na {platform} vydání nainstalovat nelze. Servery používají výchozí spustitelný soubor.',
  'this system': 'tento systém',
  "{version} is available. Once installed, pick it in a server's settings.":
    'Je dostupná verze {version}. Po instalaci ji vyberte v nastavení serveru.',
  'Installing…': 'Instalace…',
  'Install latest stable': 'Nainstalovat nejnovější stabilní',
  'Could not reach the ARM64 releases on GitHub': 'Nepodařilo se načíst vydání pro ARM64 z GitHubu',
  'Could not reach the JGRPP releases on GitHub': 'Nepodařilo se načíst vydání JGRPP z GitHubu',
  'Could not reach the release server': 'Nepodařilo se spojit se serverem s vydáními',
  'Show testing / RC releases': 'Zobrazit testovací / RC vydání',
  'Platform {platform}': 'Platforma {platform}',
  '· checked {time}': '· zkontrolováno {time}',
  'No {flavor} release to show.': 'Žádné vydání {flavor} k zobrazení.',
  Testing: 'Testovací',
  'Shipped with the container image and installed again on every start':
    'Dodává se s obrazem kontejneru a při každém spuštění se nainstaluje znovu',
  Bundled: 'Přibaleno',
  Installed: 'Nainstalováno',
  '· installed {time}': '· nainstalováno {time}',
  'Used by': ['Používá', 'Používají', 'Používají'],
  'Delete {version}': 'Smazat {version}',
  Delete: 'Smazat',
  'Install {version}': 'Nainstalovat {version}',
  Install: 'Nainstalovat',
  'Delete {version}?': 'Smazat {version}?',
  'Delete version': 'Smazat verzi',
  'The files of this release are removed. It can be installed again later.':
    'Soubory tohoto vydání budou odstraněny. Později je lze nainstalovat znovu.',
  'This release is bundled in the container image: installing it again, or the next restart of the manager, restores it from there without a download.':
    'Toto vydání je součástí obrazu kontejneru: opětovná instalace nebo příští restart manageru jej odtud obnoví bez stahování.',
  'In use by active servers: {names}. Stop them first.': 'Používají ji aktivní servery: {names}. Nejprve je zastavte.',
  'Pinned by {names}.': 'Verzi mají připnutou servery: {names}.',
  'Delete anyway. These servers need this version reinstalled, or another one, to start.':
    'Přesto smazat. Tyto servery půjdou spustit až po opětovné instalaci této verze nebo po výběru jiné.',
};

export default messages;
