<script lang="ts">
  import ArrowLeft from '@lucide/svelte/icons/arrow-left';
  import ExternalLink from '@lucide/svelte/icons/external-link';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Plus from '@lucide/svelte/icons/plus';
  import { onMount, untrack } from 'svelte';
  import { SvelteMap } from 'svelte/reactivity';
  import Alert from '../components/Alert.svelte';
  import Card from '../components/Card.svelte';
  import FormField from '../components/FormField.svelte';
  import NewGameSettingsCard from '../components/NewGameSettingsCard.svelte';
  import VersionOptions from '../components/VersionOptions.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import {
    ApiError,
    createServer,
    getSettingsCatalog,
    type Landscape,
    type ServerGameType,
    type SettingCategory,
    type SettingDef,
    type SettingValue,
    type TownName,
  } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { utf8Length } from '../lib/format';
  import { i18n, rich, t } from '../lib/i18n.svelte';
  import { ID_MINUTES_PER_YEAR, ID_TIMEKEEPING, validateSetting, type DraftValue } from '../lib/settings-meta';
  import { link, router, serverHref } from '../lib/router.svelte';
  import {
    amountOfRiversFor,
    AUTOSAVE_OPTIONS,
    formatTileCount,
    GAME_TYPES,
    INDUSTRY_DENSITY_OPTIONS,
    JGRPP_MAX_MAP_TILES_BITS,
    LANDSCAPES,
    LARGE_MAP_WARNING_BITS,
    mapSizesFor,
    SEA_LEVEL_OPTIONS,
    SMOOTHNESS_OPTIONS,
    TERRAIN_TYPES,
    TOWN_COUNT_OPTIONS,
    TOWN_NAMES,
    VARIETY_OPTIONS,
    WATER_BORDER_EDGES,
    WATER_BORDER_RANDOM,
  } from '../lib/server-meta';
  import { servers } from '../lib/servers.svelte';
  import { system } from '../lib/system.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import {
    defaultVersionLabel,
    flavorLabel,
    flavorOf,
    formatVersionLabel,
    installedDefault,
    versionsResource,
  } from '../lib/versions.svelte';

  type Field =
    | 'name'
    | 'description'
    | 'serverPassword'
    | 'rconPassword'
    | 'gamePort'
    | 'maxClients'
    | 'maxCompanies'
    | 'minActiveClients'
    | 'startingYear'
    | 'mapY'
    | 'customTerrainType'
    | 'customTownNumber'
    | 'customIndustryNumber'
    | 'customSeaLevel'
    | 'openttdVersion';

  // OpenTTD silently truncates longer strings, so the limits are in bytes.
  const NAME_BYTES = 79;
  const PASSWORD_BYTES = 32;
  const DESCRIPTION_BYTES = 1_000;

  let name = $state('');
  let description = $state('');
  let serverGameType = $state<ServerGameType>('local');
  let serverPassword = $state('');
  let rconPassword = $state('');
  // Number inputs yield `null` while empty.
  let gamePort = $state<number | null>(0);
  let maxClients = $state<number | null>(25);
  let maxCompanies = $state<number | null>(15);
  let minActiveClients = $state<number | null>(0);
  let landscape = $state<Landscape>('temperate');
  let townName = $state<TownName>('english');
  let mapX = $state(9);
  let mapY = $state(9);
  let startingYear = $state<number | null>(1950);
  let terrainType = $state(1);
  let customTerrainType = $state<number | null>(30);
  let variety = $state(0);
  let smoothness = $state(1);
  let amountOfRivers = $state(2);
  let numberTowns = $state(2);
  let customTownNumber = $state<number | null>(20);
  let industryDensity = $state(4);
  let customIndustryNumber = $state<number | null>(20);
  let seaLevel = $state(0);
  let customSeaLevel = $state<number | null>(10);
  let borderMode = $state<'manual' | 'random'>('manual');
  /** Bitmask (NE=1, SE=2, SW=4, NW=8) used when `borderMode === 'manual'`. */
  let waterBordersMask = $state(15);
  let autosave = $state('monthly');

  function toggleWaterBorder(bit: number): void {
    waterBordersMask = waterBordersMask ^ bit;
  }
  let autoStart = $state(false);
  let autoRestart = $state(true);
  let loadLatestAutosave = $state(true);
  /** The version picked in the form; `null` until the user picks one. */
  let chosenVersion = $state<string | null>(null);

  const versions = versionsResource();
  const installed = $derived(versions.data?.installed ?? []);
  /** The default release, which new servers are pinned to once it is installed. */
  const pinnedDefault = $derived(installedDefault(versions.data));
  /** Empty runs the default system binary, only offered while the default release is not installed. */
  const openttdVersion = $derived(chosenVersion ?? pinnedDefault);
  /** The selected version was deleted while the form was open. */
  const versionGone = $derived(
    openttdVersion !== '' && !installed.some((entry) => entry.version === openttdVersion),
  );
  /** Whether it is settled what the default version is, even if that is "unknown". */
  const versionsLoaded = $derived(versions.data !== null || versions.error !== null);
  /** The release the server will run: the selected version, else the default one. */
  const selectedVersion = $derived(openttdVersion || (versions.data?.defaultVersion ?? ''));
  const selectedFlavor = $derived(flavorOf(selectedVersion));
  const jgrpp = $derived(selectedFlavor === 'jgrpp');
  const mapSizes = $derived(mapSizesFor(selectedFlavor));
  const mapBits = $derived(mapX + mapY);
  const mapTooLarge = $derived(jgrpp && mapBits > JGRPP_MAX_MAP_TILES_BITS);
  const mapIsHeavy = $derived(jgrpp && !mapTooLarge && mapBits > LARGE_MAP_WARNING_BITS);

  let submitting = $state(false);
  let submitted = $state(false);
  let failure = $state<string | null>(null);
  let touched = $state<Partial<Record<Field, boolean>>>({});

  // Settings already edited via the dedicated World Generation controls above.
  const DEDICATED_NEW_GAME_IDS = new Set([
    'game_creation.landscape',
    'game_creation.starting_year',
    'game_creation.map_x',
    'game_creation.map_y',
    'difficulty.terrain_type',
    'game_creation.custom_terrain_type',
    'game_creation.town_name',
    'game_creation.variety',
    'difficulty.number_towns',
    'game_creation.custom_town_number',
    'game_creation.tgen_smoothness',
    'game_creation.custom_industry_number',
    'game_creation.amount_of_rivers',
    'difficulty.quantity_sea_lakes',
    'game_creation.custom_sea_level',
    'game_creation.water_borders',
  ]);

  let catalogCategories = $state.raw<SettingCategory[]>([]);
  let catalogDefs = $state.raw<SettingDef[]>([]);
  let catalogLoading = $state(false);
  let catalogError = $state<string | null>(null);
  /** The version the loaded catalog describes. */
  let catalogVersion = $state<string | null>(null);
  const extraSettings = new SvelteMap<string, DraftValue>();
  let lockedRulesCard = $state<NewGameSettingsCard>();

  /** The rules of a catalog that are fixed once the map has started and have no control above. */
  function lockedRules(defs: SettingDef[]): SettingDef[] {
    const locked = defs.filter((def) => def.applyMode === 'new_game_only' && !DEDICATED_NEW_GAME_IDS.has(def.id));
    // JGRPP 0.69 locks the length of a year but not the timekeeping it depends on,
    // without which it cannot be changed here.
    return locked.some((def) => def.id === ID_TIMEKEEPING)
      ? locked
      : locked.filter((def) => def.id !== ID_MINUTES_PER_YEAR);
  }

  const lockedGameDefs = $derived(lockedRules(catalogDefs));
  /** Edits made for the previous version must not be sent before the new catalog is known. */
  const catalogStale = $derived(catalogVersion !== selectedVersion && catalogError === null);

  const invalidExtraSetting = $derived.by((): SettingDef | undefined => {
    for (const def of lockedGameDefs) {
      const draft = extraSettings.get(def.id);
      if (draft !== undefined && validateSetting(def, draft, { flavor: flavorOf(catalogVersion ?? '') }) !== undefined) {
        return def;
      }
    }
    return undefined;
  });

  /** Only the latest request may update the form: answers can arrive out of order. */
  let catalogRequest = 0;

  async function loadCatalog(version: string): Promise<void> {
    const request = ++catalogRequest;
    catalogLoading = true;
    catalogError = null;
    try {
      const response = await getSettingsCatalog(version);
      if (request !== catalogRequest) return;
      // Keep only the edits that still mean something for this version.
      const defs = new Map(lockedRules(response.catalog).map((def) => [def.id, def]));
      for (const [id, draft] of [...extraSettings]) {
        const def = defs.get(id);
        if (!def || validateSetting(def, draft, { flavor: response.flavor }) !== undefined) {
          extraSettings.delete(id);
        }
      }
      catalogCategories = response.categories;
      catalogDefs = response.catalog;
      catalogVersion = version;
    } catch (error) {
      if (request !== catalogRequest) return;
      catalogCategories = [];
      catalogDefs = [];
      if (!isUnauthorized(error)) catalogError = errorMessage(error);
    } finally {
      if (request === catalogRequest) catalogLoading = false;
    }
  }

  // The rules on offer depend on the version: load them again when it changes.
  $effect(() => {
    const version = selectedVersion;
    if (versionsLoaded) untrack(() => void loadCatalog(version));
  });

  // Vanilla has smaller maps and fewer river densities than JGRPP.
  $effect(() => {
    if (selectedFlavor === 'jgrpp') return;
    untrack(() => {
      mapX = Math.min(mapX, 12);
      mapY = Math.min(mapY, 12);
      amountOfRivers = Math.min(amountOfRivers, 3);
    });
  });

  onMount(() => {
    system.load();
    return versions.start();
  });

  const entered = $derived(
    JSON.stringify([
      name, description, serverGameType, serverPassword, rconPassword, chosenVersion,
      gamePort, maxClients, maxCompanies, minActiveClients,
      landscape, townName, mapX, mapY, startingYear,
      terrainType, customTerrainType, variety, smoothness, amountOfRivers,
      numberTowns, customTownNumber, industryDensity, customIndustryNumber,
      seaLevel, customSeaLevel, borderMode, waterBordersMask,
      autosave, autoStart, autoRestart, loadLatestAutosave,
      [...extraSettings],
    ]),
  );
  const untouched = untrack(() => entered);
  // While it is being created the server no longer depends on this page.
  $effect(() => router.guard(() => !submitting && entered !== untouched));

  const portRange = $derived(system.info?.portRange ?? null);
  const portHint = $derived.by(() => {
    const range = portRange ? `${portRange.start}–${portRange.end}` : null;
    if (!gamePort) {
      return range ? t('0 assigns the first free port in {range}.', { range }) : t('0 assigns a free port.');
    }
    if (range && portRange && (gamePort < portRange.start || gamePort > portRange.end)) {
      return t('Outside the configured range {range}: make sure this port is published.', { range });
    }
    return range ? t('Configured range: {range}.', { range }) : t('Port the game listens on.');
  });

  function checkInteger(value: number | null, min: number, max: number): string | undefined {
    return value !== null && Number.isInteger(value) && value >= min && value <= max
      ? undefined
      : t('Enter a whole number from {min} to {max}.', { min, max });
  }

  function checkPassword(value: string): string | undefined {
    if (utf8Length(value) > PASSWORD_BYTES) return t('Use at most {limit} bytes.', { limit: PASSWORD_BYTES });
    return value === '*' ? t('OpenTTD reads “*” as no password.') : undefined;
  }

  const errors = $derived.by((): Partial<Record<Field, string>> => {
    const owner = servers.list.find((server) => server.gamePort === gamePort);
    const all: Record<Field, string | undefined> = {
      name: !name.trim()
        ? t('A name is required.')
        : utf8Length(name.trim()) > NAME_BYTES
          ? t('Use at most {limit} bytes.', { limit: NAME_BYTES })
          : undefined,
      description:
        utf8Length(description.trim()) > DESCRIPTION_BYTES
          ? t('Use at most {limit} bytes.', { limit: DESCRIPTION_BYTES })
          : undefined,
      serverPassword: checkPassword(serverPassword),
      rconPassword: checkPassword(rconPassword),
      gamePort:
        checkInteger(gamePort, 0, 65_535) ??
        (owner ? t('Already used by “{name}”.', { name: owner.name }) : undefined),
      maxClients: checkInteger(maxClients, 2, 255),
      maxCompanies: checkInteger(maxCompanies, 1, 15),
      minActiveClients: checkInteger(minActiveClients, 0, 255),
      startingYear: checkInteger(startingYear, 1, 5_000_000),
      customTerrainType: terrainType === 5 ? checkInteger(customTerrainType, 1, 255) : undefined,
      customTownNumber: numberTowns === 4 ? checkInteger(customTownNumber, 1, 5_000) : undefined,
      customIndustryNumber: industryDensity === 6 ? checkInteger(customIndustryNumber, 1, 64_000) : undefined,
      customSeaLevel: seaLevel === 4 ? checkInteger(customSeaLevel, 1, 90) : undefined,
      mapY: mapTooLarge
        ? t('Width and height together are limited to 2^{bits} tiles (256M): pick a smaller height or width.', {
            bits: JGRPP_MAX_MAP_TILES_BITS,
          })
        : undefined,
      openttdVersion: versionGone ? t('This version is not installed any more.') : undefined,
    };
    return Object.fromEntries(Object.entries(all).filter(([, message]) => message !== undefined));
  });

  /** Errors appear once a field has been left, or after a submission attempt. */
  function shown(field: Field): string | undefined {
    return submitted || touched[field] ? errors[field] : undefined;
  }

  function control(field: Field) {
    return {
      id: field,
      'aria-invalid': shown(field) !== undefined,
      'aria-describedby': `${field}-help`,
      onblur: () => {
        touched[field] = true;
      },
    };
  }

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (submitting) return;
    submitted = true;
    failure = null;
    const invalid = Object.keys(errors)[0];
    if (invalid) {
      document.getElementById(invalid)?.focus();
      return;
    }
    if (invalidExtraSetting) {
      await lockedRulesCard?.reveal(invalidExtraSetting.id);
      return;
    }

    const customSettings: Record<string, SettingValue> = {};
    for (const def of lockedGameDefs) {
      const draft = extraSettings.get(def.id);
      if (draft !== undefined && draft !== null) customSettings[def.id] = draft;
    }

    submitting = true;
    const since = servers.mark();
    try {
      const server = await createServer({
        name: name.trim(),
        description: description.trim(),
        serverGameType,
        serverPassword: serverPassword || undefined,
        rconPassword: rconPassword || undefined,
        gamePort: gamePort ?? 0,
        maxClients: maxClients ?? undefined,
        maxCompanies: maxCompanies ?? undefined,
        minActiveClients: minActiveClients ?? 0,
        landscape,
        townName,
        mapX,
        mapY,
        startingYear: startingYear ?? undefined,
        terrainType,
        customTerrainType: terrainType === 5 ? (customTerrainType ?? undefined) : undefined,
        variety,
        smoothness,
        amountOfRivers,
        numberTowns,
        customTownNumber: numberTowns === 4 ? (customTownNumber ?? undefined) : undefined,
        industryDensity,
        customIndustryNumber: industryDensity === 6 ? (customIndustryNumber ?? undefined) : undefined,
        seaLevel,
        customSeaLevel: seaLevel === 4 ? (customSeaLevel ?? undefined) : undefined,
        waterBorders: borderMode === 'random' ? WATER_BORDER_RANDOM : waterBordersMask,
        autosave,
        autoStart,
        autoRestart,
        loadLatestAutosave,
        openttdVersion: openttdVersion || undefined,
        settings: Object.keys(customSettings).length > 0 ? customSettings : undefined,
      });
      servers.upsert(server, since);
      toasts.success(t('Server created'), server.name);
      // Do not pull the user back if they moved on while waiting.
      if (router.route.name === 'server-create') router.navigate(serverHref(server.id));
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) return;
      failure = error instanceof Error ? error.message : String(error);
    } finally {
      submitting = false;
    }
  }
</script>

<form class="mx-auto max-w-3xl space-y-6" novalidate onsubmit={submit}>
  <a href="/" use:link class="inline-flex items-center gap-1.5 text-sm text-muted hover:text-fg-strong">
    <ArrowLeft class="size-4" />
    {t('Dashboard')}
  </a>

  <Card title={t('General')} description={t('How the server presents itself')}>
    <div class="grid gap-x-4 gap-y-2 p-4 sm:grid-cols-2 sm:p-5">
      <FormField
        id="name"
        label={t('Name')}
        hint={t('{used} / {limit} bytes', { used: utf8Length(name.trim()), limit: NAME_BYTES })}
        error={shown('name')}
        class="sm:col-span-2"
      >
        <input {...control('name')} class="input" required placeholder={t('My transport empire')} bind:value={name} />
      </FormField>

      <FormField
        id="description"
        label={t('Description')}
        optional
        hint={t('Shown in this control panel and on the public status page, if you enable it later.')}
        error={shown('description')}
        class="sm:col-span-2"
      >
        <textarea {...control('description')} class="input resize-y" rows="2" bind:value={description}></textarea>
      </FormField>

      <FormField
        id="serverGameType"
        label={t('Visibility')}
        hint={serverGameType === 'public'
          ? t('Public servers must be reachable from the internet on their game port.')
          : undefined}
        class="sm:col-span-2"
      >
        <select id="serverGameType" class="input" bind:value={serverGameType}>
          {#each GAME_TYPES as option (option.value)}
            <option value={option.value}>{t(option.label)}</option>
          {/each}
        </select>
      </FormField>

      <div class="min-w-0 sm:col-span-2">
        <FormField
          id="openttdVersion"
          label={t('OpenTTD version')}
          hint={versions.error
            ? t('Could not list the installed versions: {error}', { error: versions.error })
            : versions.data === null
              ? t('Loading the installed versions…')
              : undefined}
          error={errors.openttdVersion}
        >
          <div class="flex items-center gap-2">
            <select
              {...control('openttdVersion')}
              class="input min-w-0 flex-1"
              bind:value={() => openttdVersion, (next: string) => (chosenVersion = next)}
            >
              <VersionOptions
                {installed}
                bundledVersion={versions.data?.bundledVersion}
                defaultLabel={pinnedDefault === '' || openttdVersion === '' ? defaultVersionLabel(versions.data) : null}
                unlisted={versionGone
                  ? {
                      value: openttdVersion,
                      label: t('{version} (not installed)', { version: formatVersionLabel(openttdVersion) }),
                    }
                  : null}
              />
            </select>
            <span
              class="badge shrink-0 {jgrpp ? '!tone-special' : ''}"
              title={jgrpp ? t("JGR's Patch Pack: bigger maps and more settings") : t('Vanilla OpenTTD')}
            >
              {flavorLabel(selectedFlavor)}
            </span>
          </div>
        </FormField>
        <!-- In a new tab, to keep this form. The list above follows installations live. -->
        <a
          href="/system"
          target="_blank"
          class="inline-flex items-center gap-1 text-xs text-accent-fg underline underline-offset-2"
        >
          {t('Install more versions')}
          <ExternalLink class="size-3.5" />
          <span class="sr-only">{t('(opens in a new tab)')}</span>
        </a>
      </div>

      <FormField
        id="serverPassword"
        label={t('Server password')}
        optional
        hint={t('Required to join. At most {limit} bytes.', { limit: PASSWORD_BYTES })}
        error={shown('serverPassword')}
      >
        <PasswordInput
          id="serverPassword"
          autocomplete="new-password"
          invalid={shown('serverPassword') !== undefined}
          bind:value={serverPassword}
          onblur={() => (touched.serverPassword = true)}
        />
      </FormField>

      <FormField
        id="rconPassword"
        label={t('RCON password')}
        optional
        hint={t('Lets players administer the server in game.')}
        error={shown('rconPassword')}
      >
        <PasswordInput
          id="rconPassword"
          autocomplete="new-password"
          invalid={shown('rconPassword') !== undefined}
          bind:value={rconPassword}
          onblur={() => (touched.rconPassword = true)}
        />
      </FormField>
    </div>
  </Card>

  <Card title={t('Network & limits')}>
    <div class="grid gap-x-4 gap-y-2 p-4 sm:grid-cols-2 sm:p-5">
      <FormField id="gamePort" label={t('Game port')} hint={portHint} error={shown('gamePort')}>
        <input {...control('gamePort')} class="input font-mono" type="number" min="0" max="65535" bind:value={gamePort} />
      </FormField>

      <FormField id="maxClients" label={t('Max clients')} hint={t('{min} to {max}.', { min: 2, max: 255 })} error={shown('maxClients')}>
        <input {...control('maxClients')} class="input" type="number" min="2" max="255" bind:value={maxClients} />
      </FormField>

      <FormField id="maxCompanies" label={t('Max companies')} hint={t('{min} to {max}.', { min: 1, max: 15 })} error={shown('maxCompanies')}>
        <input {...control('maxCompanies')} class="input" type="number" min="1" max="15" bind:value={maxCompanies} />
      </FormField>

      <FormField
        id="minActiveClients"
        label={t('Min active clients')}
        hint={t('The game auto-pauses while fewer players are connected. 0 never pauses.')}
        error={shown('minActiveClients')}
      >
        <input {...control('minActiveClients')} class="input" type="number" min="0" max="255" bind:value={minActiveClients} />
      </FormField>
    </div>
  </Card>

  <Card title={t('World generation')} description={t('Used when a new map is generated')}>
    <div class="grid gap-x-4 gap-y-2 p-4 sm:grid-cols-2 sm:p-5">
      <FormField id="landscape" label={t('Climate')}>
        <select id="landscape" class="input" bind:value={landscape}>
          {#each LANDSCAPES as option (option.value)}
            <option value={option.value}>{t(option.label)}</option>
          {/each}
        </select>
      </FormField>

      <FormField id="startingYear" label={t('Starting year')} error={shown('startingYear')}>
        <input {...control('startingYear')} class="input" type="number" min="1" max="5000000" bind:value={startingYear} />
      </FormField>

      <FormField id="mapX" label={t('Map width')} hint={t('Tiles.')}>
        <select id="mapX" class="input" aria-invalid={mapTooLarge} bind:value={mapX}>
          {#each mapSizes as option (option.value)}
            <option value={option.value}>{option.label}</option>
          {/each}
        </select>
      </FormField>

      <FormField
        id="mapY"
        label={t('Map height')}
        error={errors.mapY}
        hint={!jgrpp && mapBits >= 22 ? t('Very large maps need a lot of memory and CPU.') : t('Tiles.')}
      >
        <select id="mapY" class="input" aria-invalid={mapTooLarge} aria-describedby="mapY-help" bind:value={mapY}>
          {#each mapSizes as option (option.value)}
            <option value={option.value}>{option.label}</option>
          {/each}
        </select>
      </FormField>

      {#if mapIsHeavy}
        <div class="sm:col-span-2">
          <Alert tone="warn" title={t('Large map: {size}', { size: formatTileCount(mapBits) })}>
            {#each rich(
              t(
                '{width}×{height} tiles needs a lot of RAM (up to 3 GiB or more at 256M tiles) and makes generating and saving the map much slower. Consider the <code>zstd</code> savegame compression under Autosave settings.',
                { width: (2 ** mapX).toLocaleString(i18n.tag), height: (2 ** mapY).toLocaleString(i18n.tag) },
              ),
            ) as part, index (index)}
              {#if part.slot === 'code'}<code class="font-mono">{part.text}</code>
              {:else}{part.text}{/if}
            {/each}
          </Alert>
        </div>
      {/if}

      <FormField id="terrainType" label={t('Terrain type')}>
        <select id="terrainType" class="input" bind:value={terrainType}>
          {#each TERRAIN_TYPES as option (option.value)}
            <option value={option.value}>{t(option.label)}</option>
          {/each}
        </select>
      </FormField>

      <FormField id="townName" label={t('Town names')} hint={t('Style of town names generated on new maps.')}>
        <select id="townName" class="input" bind:value={townName}>
          {#each TOWN_NAMES as option (option.value)}
            <option value={option.value}>{t(option.label)}</option>
          {/each}
        </select>
      </FormField>

      {#if terrainType === 5}
        <FormField
          id="customTerrainType"
          label={t('Custom max terrain height')}
          hint={t('Maximum height level (1 to 255).')}
          error={shown('customTerrainType')}
          class="sm:col-span-2"
        >
          <input
            {...control('customTerrainType')}
            class="input"
            type="number"
            min="1"
            max="255"
            bind:value={customTerrainType}
          />
        </FormField>
      {/if}

      <FormField id="variety" label={t('Variety distribution')}>
        <select id="variety" class="input" bind:value={variety}>
          {#each VARIETY_OPTIONS as option (option.value)}
            <option value={option.value}>{t(option.label)}</option>
          {/each}
        </select>
      </FormField>

      <FormField id="numberTowns" label={t('No. of towns')}>
        <select id="numberTowns" class="input" bind:value={numberTowns}>
          {#each TOWN_COUNT_OPTIONS as option (option.value)}
            <option value={option.value}>{t(option.label)}</option>
          {/each}
        </select>
      </FormField>

      {#if numberTowns === 4}
        <FormField
          id="customTownNumber"
          label={t('Custom town count')}
          hint={t('1 to 5,000 towns.')}
          error={shown('customTownNumber')}
          class="sm:col-span-2"
        >
          <input
            {...control('customTownNumber')}
            class="input"
            type="number"
            min="1"
            max="5000"
            bind:value={customTownNumber}
          />
        </FormField>
      {/if}

      <FormField id="smoothness" label={t('Smoothness')}>
        <select id="smoothness" class="input" bind:value={smoothness}>
          {#each SMOOTHNESS_OPTIONS as option (option.value)}
            <option value={option.value}>{t(option.label)}</option>
          {/each}
        </select>
      </FormField>

      <FormField id="industryDensity" label={t('No. of industries')}>
        <select id="industryDensity" class="input" bind:value={industryDensity}>
          {#each INDUSTRY_DENSITY_OPTIONS as option (option.value)}
            <option value={option.value}>{t(option.label)}</option>
          {/each}
        </select>
      </FormField>

      {#if industryDensity === 6}
        <FormField
          id="customIndustryNumber"
          label={t('Custom industry count')}
          hint={t('1 to 64,000 industries.')}
          error={shown('customIndustryNumber')}
          class="sm:col-span-2"
        >
          <input
            {...control('customIndustryNumber')}
            class="input"
            type="number"
            min="1"
            max="64000"
            bind:value={customIndustryNumber}
          />
        </FormField>
      {/if}

      <FormField id="amountOfRivers" label={t('Rivers')}>
        <select id="amountOfRivers" class="input" bind:value={amountOfRivers}>
          {#each amountOfRiversFor(selectedFlavor) as option (option.value)}
            <option value={option.value}>{t(option.label)}</option>
          {/each}
        </select>
      </FormField>

      <FormField id="seaLevel" label={t('Sea level')}>
        <select id="seaLevel" class="input" bind:value={seaLevel}>
          {#each SEA_LEVEL_OPTIONS as option (option.value)}
            <option value={option.value}>{t(option.label)}</option>
          {/each}
        </select>
      </FormField>

      {#if seaLevel === 4}
        <FormField
          id="customSeaLevel"
          label={t('Custom sea level (%)')}
          hint={t('Percentage of map covered by sea (1 to 90).')}
          error={shown('customSeaLevel')}
          class="sm:col-span-2"
        >
          <input
            {...control('customSeaLevel')}
            class="input"
            type="number"
            min="1"
            max="90"
            bind:value={customSeaLevel}
          />
        </FormField>
      {/if}

      <div class="space-y-2 sm:col-span-2">
        <FormField
          id="borderMode"
          label={t('Map edges')}
          hint={borderMode === 'random'
            ? t('Each edge is randomly chosen between water and freeform land.')
            : t('Click any edge below to toggle between Water and Freeform (land).')}
        >
          <select id="borderMode" class="input" bind:value={borderMode}>
            <option value="manual">{t('Manual')}</option>
            <option value="random">{t('Random')}</option>
          </select>
        </FormField>

        <div class="grid grid-cols-2 gap-2">
          {#each WATER_BORDER_EDGES as edge (edge.bit)}
            {@const isWater = (waterBordersMask & edge.bit) !== 0}
            <button
              type="button"
              disabled={borderMode === 'random'}
              onclick={() => toggleWaterBorder(edge.bit)}
              aria-pressed={borderMode === 'manual' ? isWater : undefined}
              class="flex items-center justify-between rounded-md border px-3 py-2 text-xs transition-colors {borderMode ===
              'random'
                ? 'cursor-not-allowed border-line bg-surface/50 text-subtle'
                : isWater
                  ? 'border-info/40 bg-info/10 text-info-fg hover:bg-info/20'
                  : 'border-ok/40 bg-ok/10 text-ok-fg hover:bg-ok/20'}"
            >
              <span class="font-medium">{t(edge.label)}</span>
              <span class="font-mono text-[11px] uppercase">
                {borderMode === 'random' ? t('Random') : isWater ? t('Water') : t('Freeform')}
              </span>
            </button>
          {/each}
        </div>
      </div>

      <FormField id="autosave" label={t('Autosave')} hint={t('Intervals are in real time.')} class="sm:col-span-2">
        <select id="autosave" class="input" bind:value={autosave}>
          {#each AUTOSAVE_OPTIONS as option (option.value)}
            <option value={option.value}>{t(option.label)}</option>
          {/each}
        </select>
      </FormField>
    </div>
  </Card>

  <NewGameSettingsCard
    bind:this={lockedRulesCard}
    categories={catalogCategories}
    defs={lockedGameDefs}
    drafts={extraSettings}
    loading={catalogLoading || !versionsLoaded}
    loadError={catalogError}
    disabled={submitting}
    flavor={selectedFlavor}
    onretry={() => void loadCatalog(selectedVersion)}
  />

  <Card title={t('Lifecycle')}>
    <div class="space-y-3 p-4 sm:p-5">
      <label class="flex cursor-pointer items-start gap-3 text-sm">
        <input type="checkbox" class="checkbox mt-0.5" bind:checked={loadLatestAutosave} />
        <span>
          <span class="block font-medium text-fg">{t('Always resume latest autosave on start')}</span>
          <span class="block text-xs text-subtle">
            {t(
              'Resumes the newest autosave (including the save taken on stop/shutdown), or generates a new map when none exists yet.',
            )}
          </span>
        </span>
      </label>
      <label class="flex cursor-pointer items-start gap-3 text-sm">
        <input type="checkbox" class="checkbox mt-0.5" bind:checked={autoStart} />
        <span>
          <span class="block font-medium text-fg">{t('Auto-start when the manager boots')}</span>
          <span class="block text-xs text-subtle">{t('The server is launched together with the container.')}</span>
        </span>
      </label>
      <label class="flex cursor-pointer items-start gap-3 text-sm">
        <input type="checkbox" class="checkbox mt-0.5" bind:checked={autoRestart} />
        <span>
          <span class="block font-medium text-fg">{t('Auto-restart on crash')}</span>
          <span class="block text-xs text-subtle">{t('Brings the server back after an unexpected exit.')}</span>
        </span>
      </label>
    </div>
  </Card>

  <div class="sticky bottom-3 z-20 space-y-3 rounded-xl border border-line-strong bg-surface/95 p-3 shadow-xl shadow-black/50 backdrop-blur">
    {#if failure}
      <Alert title={t('The server could not be created')}>{failure}</Alert>
    {/if}
    <div class="flex flex-wrap items-center justify-end gap-2">
      {#if submitted && (Object.keys(errors).length > 0 || invalidExtraSetting !== undefined)}
        <p class="mr-auto px-1 text-sm text-danger-fg" role="alert">{t('Fix the highlighted fields to continue.')}</p>
      {/if}
      <a href="/" use:link class="btn btn-secondary">{t('Cancel')}</a>
      <button type="submit" class="btn btn-primary" disabled={submitting || catalogStale}>
        {#if submitting}
          <LoaderCircle class="size-4 animate-spin" />
          {t('Creating…')}
        {:else}
          <Plus class="size-4" />
          {t('Create Server')}
        {/if}
      </button>
    </div>
  </div>
</form>
