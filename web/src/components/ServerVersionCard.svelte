<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Save from '@lucide/svelte/icons/save';
  import { onMount } from 'svelte';
  import type { ServerView } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { link } from '../lib/router.svelte';
  import { saveMetadata } from '../lib/server-actions';
  import { isActive } from '../lib/server-meta';
  import { toasts } from '../lib/toasts.svelte';
  import { defaultVersionLabel, versionsResource } from '../lib/versions.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';

  interface Props {
    server: ServerView;
    /** Reports whether there are unsaved edits. */
    ondirty: (dirty: boolean) => void;
  }

  let { server, ondirty }: Props = $props();

  const id = $props.id();
  const versions = versionsResource();

  /** `null` follows the live server. */
  let draft = $state<string | null>(null);
  let saving = $state(false);
  let failure = $state<string | null>(null);

  const pinned = $derived(server.openttdVersion ?? '');
  const selected = $derived(draft ?? pinned);
  const dirty = $derived(selected !== pinned);
  const installed = $derived(versions.data?.installed ?? []);
  /** The selection is not among the listed installations. */
  const unlisted = $derived(selected !== '' && !installed.some((entry) => entry.version === selected));
  const missing = $derived(unlisted && versions.data !== null);

  onMount(() => versions.start());

  $effect(() => ondirty(dirty));

  function discard(): void {
    draft = null;
    failure = null;
  }

  async function save(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (saving || !dirty || missing) return;
    saving = true;
    failure = null;
    try {
      await saveMetadata(server.id, { openttdVersion: selected });
      draft = null;
      toasts.success(
        'OpenTTD version saved',
        isActive(server.runtime.state) ? 'Restart the server to switch.' : undefined,
      );
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
    } finally {
      saving = false;
    }
  }
</script>

<Card title="OpenTTD version" description="The release this server runs">
  <form class="space-y-3 p-4 sm:p-5" onsubmit={save}>
    <div class="flex flex-wrap items-center gap-2">
      <label for="{id}-version" class="sr-only">OpenTTD version</label>
      <select
        id="{id}-version"
        class="input !w-auto flex-1 basis-56"
        aria-invalid={missing}
        aria-describedby="{id}-help"
        disabled={saving}
        bind:value={() => selected, (next: string) => (draft = next)}
      >
        <option value="">{defaultVersionLabel(versions.data)}</option>
        {#each installed as entry (entry.version)}
          <option value={entry.version}>{entry.version}</option>
        {/each}
        {#if unlisted}
          <option value={selected}>{selected}{missing ? ' (not installed)' : ''}</option>
        {/if}
      </select>
      {#if dirty}
        <button type="button" class="btn btn-secondary" disabled={saving} onclick={discard}>Discard</button>
        <button type="submit" class="btn btn-primary" disabled={saving || missing}>
          {#if saving}
            <LoaderCircle class="size-4 animate-spin" />
          {:else}
            <Save class="size-4" />
          {/if}
          Save version
        </button>
      {/if}
    </div>

    <p id="{id}-help" class="text-xs {missing ? 'text-amber-300' : 'text-zinc-500'}">
      {#if missing}
        OpenTTD {selected} is not installed. Install it again or pick another version.
      {:else}
        Savegames made by a newer release cannot be loaded by an older one.
      {/if}
      <a href="/system" use:link class="text-emerald-300 underline underline-offset-2">Manage versions</a>
    </p>

    {#if versions.error}
      <Alert tone="warn" title="Could not list the installed versions">{versions.error}</Alert>
    {/if}
    {#if failure}
      <Alert title="Could not save">{failure}</Alert>
    {/if}
  </form>
</Card>
