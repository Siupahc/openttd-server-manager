<script lang="ts">
  import Search from '@lucide/svelte/icons/search';
  import type { ServerView } from '../lib/api';
  import { msg, t } from '../lib/i18n.svelte';
  import { router } from '../lib/router.svelte';
  import GuidedSettings from './GuidedSettings.svelte';
  import PillGroup from './PillGroup.svelte';
  import RawConfigEditor from './RawConfigEditor.svelte';
  import ServerVersionCard from './ServerVersionCard.svelte';

  /** The parent recreates this component when the server id changes. */
  let { server }: { server: ServerView } = $props();

  type Mode = 'guided' | 'raw';

  const MODES: readonly { value: Mode; label: string }[] = [
    { value: 'guided', label: msg('Guided Settings') },
    { value: 'raw', label: msg('Raw INI') },
  ];
  const modes = $derived(MODES.map((option) => ({ ...option, label: t(option.label) })));

  let mode = $state<Mode>('guided');
  /** The raw editor loads on first use, then stays so that edits survive. */
  let rawOpened = $state(false);
  let guidedDirty = $state(false);
  let rawDirty = $state(false);
  let versionDirty = $state(false);
  let query = $state('');

  /** A search hides the cards it does not match, but never unsaved edits. */
  const VERSION_TERMS = msg('openttd version release build vanilla jgrpp');
  const showVersion = $derived(
    mode === 'raw' || versionDirty || t(VERSION_TERMS).includes(query.trim().toLowerCase()),
  );

  $effect(() => router.guard(() => guidedDirty || rawDirty || versionDirty));

  function select(next: Mode): void {
    mode = next;
    if (next === 'raw') rawOpened = true;
  }
</script>

<div class="space-y-4">
  <div class="flex flex-wrap items-center gap-3">
    <PillGroup label={t('Editing mode')} variant="segmented" options={modes} value={mode} onselect={select} />
    {#if mode === 'guided'}
      <label class="relative min-w-0 flex-1 basis-60">
        <span class="sr-only">{t('Search settings')}</span>
        <Search class="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-subtle" />
        <input type="search" class="input !pl-9" placeholder={t('Search settings…')} bind:value={query} />
      </label>
    {/if}
  </div>

  <div hidden={!showVersion}>
    <ServerVersionCard {server} ondirty={(dirty) => (versionDirty = dirty)} />
  </div>

  <div hidden={mode !== 'guided'}>
    <GuidedSettings {server} bind:query ondirty={(dirty) => (guidedDirty = dirty)} />
  </div>
  {#if rawOpened}
    <div hidden={mode !== 'raw'}>
      <RawConfigEditor {server} ondirty={(dirty) => (rawDirty = dirty)} />
    </div>
  {/if}
</div>
