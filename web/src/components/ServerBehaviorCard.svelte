<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Save from '@lucide/svelte/icons/save';
  import type { ServerView, UpdateServerRequest } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { utf8Length } from '../lib/format';
  import { saveMetadata } from '../lib/server-actions';
  import { toasts } from '../lib/toasts.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import Switch from './Switch.svelte';

  interface Props {
    server: ServerView;
    /** Reports whether there are unsaved edits. */
    ondirty: (dirty: boolean) => void;
  }

  let { server, ondirty }: Props = $props();

  const DESCRIPTION_BYTES = 1_000;
  const TOGGLES = [
    {
      key: 'autoStart',
      label: 'Auto-start when the manager boots',
      hint: 'The server is launched together with the container.',
    },
    {
      key: 'autoRestart',
      label: 'Auto-restart on crash',
      hint: 'Brings the server back after an unexpected exit.',
    },
  ] as const;

  const id = $props.id();

  // Only edited fields are held here; the others follow the live server.
  let draft = $state<{ description?: string; autoStart?: boolean; autoRestart?: boolean }>({});
  let saving = $state(false);
  let failure = $state<string | null>(null);

  const description = $derived(draft.description ?? server.description);
  const descriptionBytes = $derived(utf8Length(description.trim()));
  const tooLong = $derived(descriptionBytes > DESCRIPTION_BYTES);

  const changes = $derived.by((): UpdateServerRequest => {
    const request: UpdateServerRequest = {};
    if (draft.description !== undefined && draft.description.trim() !== server.description) {
      request.description = draft.description.trim();
    }
    if (draft.autoStart !== undefined && draft.autoStart !== server.autoStart) {
      request.autoStart = draft.autoStart;
    }
    if (draft.autoRestart !== undefined && draft.autoRestart !== server.autoRestart) {
      request.autoRestart = draft.autoRestart;
    }
    return request;
  });
  const dirty = $derived(Object.keys(changes).length > 0);

  $effect(() => ondirty(dirty));

  function discard(): void {
    draft = {};
    failure = null;
  }

  async function save(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (saving || !dirty || tooLong) return;
    saving = true;
    failure = null;
    try {
      await saveMetadata(server.id, changes);
      draft = {};
      toasts.success('Server behavior saved');
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
    } finally {
      saving = false;
    }
  }
</script>

<Card title="Server behavior" description="How the manager treats this server">
  <form class="space-y-4 p-4 sm:p-5" novalidate onsubmit={save}>
    <div>
      <label for="{id}-description" class="mb-1 block text-sm font-medium text-zinc-300">Description</label>
      <textarea
        id="{id}-description"
        class="input resize-y"
        rows="2"
        aria-invalid={tooLong}
        aria-describedby="{id}-description-help"
        disabled={saving}
        bind:value={() => description, (next: string) => (draft.description = next)}
      ></textarea>
      <p id="{id}-description-help" class="mt-1 text-xs {tooLong ? 'text-rose-300' : 'text-zinc-500'}">
        Only shown in this control panel. {descriptionBytes} / {DESCRIPTION_BYTES} bytes.
      </p>
    </div>

    {#each TOGGLES as toggle (toggle.key)}
      <div class="flex items-start justify-between gap-4">
        <div class="min-w-0 text-sm">
          <p id="{id}-{toggle.key}" class="font-medium text-zinc-200">{toggle.label}</p>
          <p id="{id}-{toggle.key}-help" class="text-xs text-zinc-500">{toggle.hint}</p>
        </div>
        <Switch
          labelledby="{id}-{toggle.key}"
          describedby="{id}-{toggle.key}-help"
          checked={draft[toggle.key] ?? server[toggle.key]}
          disabled={saving}
          onchange={(checked) => (draft[toggle.key] = checked)}
        />
      </div>
    {/each}

    {#if failure}
      <Alert title="Could not save">{failure}</Alert>
    {/if}

    {#if dirty}
      <div class="flex flex-wrap justify-end gap-2 border-t border-zinc-800 pt-3">
        <button type="button" class="btn btn-secondary" disabled={saving} onclick={discard}>Discard</button>
        <button type="submit" class="btn btn-primary" disabled={saving || tooLong}>
          {#if saving}
            <LoaderCircle class="size-4 animate-spin" />
          {:else}
            <Save class="size-4" />
          {/if}
          Save behavior
        </button>
      </div>
    {/if}
  </form>
</Card>
