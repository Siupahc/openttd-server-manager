<script lang="ts">
  import ArrowLeft from '@lucide/svelte/icons/arrow-left';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Plus from '@lucide/svelte/icons/plus';
  import { onMount, tick } from 'svelte';
  import Alert from '../components/Alert.svelte';
  import Card from '../components/Card.svelte';
  import FormField from '../components/FormField.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import { ApiError, createServer, type Landscape, type ServerGameType, type TownName } from '../lib/api';
  import { utf8Length } from '../lib/format';
  import { link, router, serverHref } from '../lib/router.svelte';
  import { AUTOSAVE_OPTIONS, GAME_TYPES, LANDSCAPES, MAP_SIZES, TOWN_NAMES } from '../lib/server-meta';
  import { servers } from '../lib/servers.svelte';
  import { system } from '../lib/system.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import { defaultVersionLabel, versionsResource } from '../lib/versions.svelte';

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
  let autosave = $state('monthly');
  let autoStart = $state(false);
  let autoRestart = $state(true);
  let loadLatestAutosave = $state(true);
  /** Empty runs the default system binary. */
  let openttdVersion = $state('');

  const versions = versionsResource();
  const installed = $derived(versions.data?.installed ?? []);
  /** The selected version was deleted while the form was open. */
  const versionGone = $derived(
    openttdVersion !== '' && !installed.some((entry) => entry.version === openttdVersion),
  );

  let submitting = $state(false);
  let submitted = $state(false);
  let failure = $state<string | null>(null);
  let failureBox = $state<HTMLDivElement>();
  let touched = $state<Partial<Record<Field, boolean>>>({});

  onMount(() => {
    system.load();
    return versions.start();
  });

  const portRange = $derived(system.info?.portRange ?? null);
  const portHint = $derived.by(() => {
    const range = portRange ? `${portRange.start}–${portRange.end}` : null;
    if (!gamePort) {
      return range ? `0 assigns the first free port in ${range}.` : '0 assigns a free port.';
    }
    if (portRange && (gamePort < portRange.start || gamePort > portRange.end)) {
      return `Outside the configured range ${range}: make sure this port is published.`;
    }
    return range ? `Configured range: ${range}.` : 'Port the game listens on.';
  });

  function checkInteger(value: number | null, min: number, max: number): string | undefined {
    return value !== null && Number.isInteger(value) && value >= min && value <= max
      ? undefined
      : `Enter a whole number from ${min} to ${max}.`;
  }

  function checkPassword(value: string): string | undefined {
    if (utf8Length(value) > PASSWORD_BYTES) return `Use at most ${PASSWORD_BYTES} bytes.`;
    return value === '*' ? 'OpenTTD reads “*” as no password.' : undefined;
  }

  const errors = $derived.by((): Partial<Record<Field, string>> => {
    const owner = servers.list.find((server) => server.gamePort === gamePort);
    const all: Record<Field, string | undefined> = {
      name: !name.trim()
        ? 'A name is required.'
        : utf8Length(name.trim()) > NAME_BYTES
          ? `Use at most ${NAME_BYTES} bytes.`
          : undefined,
      description:
        utf8Length(description.trim()) > DESCRIPTION_BYTES
          ? `Use at most ${DESCRIPTION_BYTES} bytes.`
          : undefined,
      serverPassword: checkPassword(serverPassword),
      rconPassword: checkPassword(rconPassword),
      gamePort:
        checkInteger(gamePort, 0, 65_535) ??
        (owner ? `Already used by “${owner.name}”.` : undefined),
      maxClients: checkInteger(maxClients, 2, 255),
      maxCompanies: checkInteger(maxCompanies, 1, 15),
      minActiveClients: checkInteger(minActiveClients, 0, 255),
      startingYear: checkInteger(startingYear, 1, 5_000_000),
      openttdVersion: versionGone ? 'This version is not installed any more.' : undefined,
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
        autosave,
        autoStart,
        autoRestart,
        loadLatestAutosave,
        openttdVersion: openttdVersion || undefined,
      });
      servers.upsert(server, since);
      toasts.success('Server created', server.name);
      // Do not pull the user back if they moved on while waiting.
      if (router.route.name === 'server-create') router.navigate(serverHref(server.id));
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) return;
      failure = error instanceof Error ? error.message : String(error);
      await tick();
      failureBox?.scrollIntoView({ block: 'nearest' });
    } finally {
      submitting = false;
    }
  }
</script>

<form class="mx-auto max-w-3xl space-y-6" novalidate onsubmit={submit}>
  <a href="/" use:link class="inline-flex items-center gap-1.5 text-sm text-zinc-400 hover:text-zinc-100">
    <ArrowLeft class="size-4" />
    Dashboard
  </a>

  <Card title="General" description="How the server presents itself">
    <div class="grid gap-x-4 gap-y-2 p-4 sm:grid-cols-2 sm:p-5">
      <FormField
        id="name"
        label="Name"
        hint="{utf8Length(name.trim())} / {NAME_BYTES} bytes"
        error={shown('name')}
        class="sm:col-span-2"
      >
        <input {...control('name')} class="input" required placeholder="My transport empire" bind:value={name} />
      </FormField>

      <FormField
        id="description"
        label="Description"
        optional
        hint="Only shown in this control panel."
        error={shown('description')}
        class="sm:col-span-2"
      >
        <textarea {...control('description')} class="input resize-y" rows="2" bind:value={description}></textarea>
      </FormField>

      <FormField
        id="serverGameType"
        label="Visibility"
        hint={serverGameType === 'public'
          ? 'Public servers must be reachable from the internet on their game port.'
          : undefined}
        class="sm:col-span-2"
      >
        <select id="serverGameType" class="input" bind:value={serverGameType}>
          {#each GAME_TYPES as option (option.value)}
            <option value={option.value}>{option.label}</option>
          {/each}
        </select>
      </FormField>

      <div class="min-w-0 sm:col-span-2">
        <FormField
          id="openttdVersion"
          label="OpenTTD version"
          hint={versions.error
            ? `Could not list the installed versions: ${versions.error}`
            : versions.data === null
              ? 'Loading the installed versions…'
              : undefined}
          error={errors.openttdVersion}
        >
          <select {...control('openttdVersion')} class="input" bind:value={openttdVersion}>
            <option value="">{defaultVersionLabel(versions.data)}</option>
            {#each installed as entry (entry.version)}
              <option value={entry.version}>{entry.version}</option>
            {/each}
            {#if versionGone}
              <option value={openttdVersion}>{openttdVersion} (not installed)</option>
            {/if}
          </select>
        </FormField>
        <a href="/system" use:link class="text-xs text-emerald-300 underline underline-offset-2">
          Install more versions
        </a>
      </div>

      <FormField
        id="serverPassword"
        label="Server password"
        optional
        hint="Required to join. At most {PASSWORD_BYTES} bytes."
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
        label="RCON password"
        optional
        hint="Lets players administer the server in game."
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

  <Card title="Network & limits">
    <div class="grid gap-x-4 gap-y-2 p-4 sm:grid-cols-2 sm:p-5">
      <FormField id="gamePort" label="Game port" hint={portHint} error={shown('gamePort')}>
        <input {...control('gamePort')} class="input font-mono" type="number" min="0" max="65535" bind:value={gamePort} />
      </FormField>

      <FormField id="maxClients" label="Max clients" hint="2 to 255." error={shown('maxClients')}>
        <input {...control('maxClients')} class="input" type="number" min="2" max="255" bind:value={maxClients} />
      </FormField>

      <FormField id="maxCompanies" label="Max companies" hint="1 to 15." error={shown('maxCompanies')}>
        <input {...control('maxCompanies')} class="input" type="number" min="1" max="15" bind:value={maxCompanies} />
      </FormField>

      <FormField
        id="minActiveClients"
        label="Min active clients"
        hint="The game auto-pauses while fewer players are connected. 0 never pauses."
        error={shown('minActiveClients')}
      >
        <input {...control('minActiveClients')} class="input" type="number" min="0" max="255" bind:value={minActiveClients} />
      </FormField>
    </div>
  </Card>

  <Card title="World generation" description="Used when a new map is generated">
    <div class="grid gap-x-4 gap-y-2 p-4 sm:grid-cols-2 sm:p-5">
      <FormField id="landscape" label="Landscape">
        <select id="landscape" class="input" bind:value={landscape}>
          {#each LANDSCAPES as option (option.value)}
            <option value={option.value}>{option.label}</option>
          {/each}
        </select>
      </FormField>

      <FormField id="startingYear" label="Starting year" error={shown('startingYear')}>
        <input {...control('startingYear')} class="input" type="number" min="1" max="5000000" bind:value={startingYear} />
      </FormField>

      <FormField id="mapX" label="Map width" hint="Tiles.">
        <select id="mapX" class="input" bind:value={mapX}>
          {#each MAP_SIZES as option (option.value)}
            <option value={option.value}>{option.label}</option>
          {/each}
        </select>
      </FormField>

      <FormField
        id="mapY"
        label="Map height"
        hint={mapX + mapY >= 22 ? 'Very large maps need a lot of memory and CPU.' : 'Tiles.'}
      >
        <select id="mapY" class="input" bind:value={mapY}>
          {#each MAP_SIZES as option (option.value)}
            <option value={option.value}>{option.label}</option>
          {/each}
        </select>
      </FormField>

      <FormField id="townName" label="Town names" hint="Style of town names generated on new maps.">
        <select id="townName" class="input" bind:value={townName}>
          {#each TOWN_NAMES as option (option.value)}
            <option value={option.value}>{option.label}</option>
          {/each}
        </select>
      </FormField>

      <FormField id="autosave" label="Autosave" hint="Intervals are in real time.">
        <select id="autosave" class="input" bind:value={autosave}>
          {#each AUTOSAVE_OPTIONS as option (option.value)}
            <option value={option.value}>{option.label}</option>
          {/each}
        </select>
      </FormField>
    </div>
  </Card>

  <Card title="Lifecycle">
    <div class="space-y-3 p-4 sm:p-5">
      <label class="flex cursor-pointer items-start gap-3 text-sm">
        <input type="checkbox" class="checkbox mt-0.5" bind:checked={loadLatestAutosave} />
        <span>
          <span class="block font-medium text-zinc-200">Always resume latest autosave on start</span>
          <span class="block text-xs text-zinc-500">
            Resumes the newest autosave (including the save taken on stop/shutdown), or generates a new map when none exists yet.
          </span>
        </span>
      </label>
      <label class="flex cursor-pointer items-start gap-3 text-sm">
        <input type="checkbox" class="checkbox mt-0.5" bind:checked={autoStart} />
        <span>
          <span class="block font-medium text-zinc-200">Auto-start when the manager boots</span>
          <span class="block text-xs text-zinc-500">The server is launched together with the container.</span>
        </span>
      </label>
      <label class="flex cursor-pointer items-start gap-3 text-sm">
        <input type="checkbox" class="checkbox mt-0.5" bind:checked={autoRestart} />
        <span>
          <span class="block font-medium text-zinc-200">Auto-restart on crash</span>
          <span class="block text-xs text-zinc-500">Brings the server back after an unexpected exit.</span>
        </span>
      </label>
    </div>
  </Card>

  <div bind:this={failureBox}>
    {#if failure}
      <Alert title="The server could not be created">{failure}</Alert>
    {:else if submitted && Object.keys(errors).length > 0}
      <Alert tone="warn">Fix the highlighted fields to continue.</Alert>
    {/if}
  </div>

  <div class="flex flex-wrap justify-end gap-2">
    <a href="/" use:link class="btn btn-secondary">Cancel</a>
    <button type="submit" class="btn btn-primary" disabled={submitting}>
      {#if submitting}
        <LoaderCircle class="size-4 animate-spin" />
        Creating…
      {:else}
        <Plus class="size-4" />
        Create Server
      {/if}
    </button>
  </div>
</form>
