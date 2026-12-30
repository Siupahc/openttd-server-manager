<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Save from '@lucide/svelte/icons/save';
  import { saveNow, type SaveFile, type ServerView } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { t } from '../lib/i18n.svelte';
  import { checkSaveStem } from '../lib/saves.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import Card from './Card.svelte';

  interface Props {
    server: ServerView;
    files: readonly SaveFile[] | null;
    onsaved: () => void;
  }

  let { server, files, onsaved }: Props = $props();

  const id = $props.id();

  let name = $state('');
  let busy = $state(false);
  let failure = $state<string | null>(null);

  const stem = $derived(name.trim().replace(/(\s*\.sav)+$/i, ''));
  const invalid = $derived(name.trim() ? checkSaveStem(stem, { console: true }) : undefined);
  const replaces = $derived(
    stem !== '' && (files?.some((file) => file.path === `${stem}.sav`) ?? false),
  );
  const blocker = $derived.by((): string | null => {
    if (server.runtime.state !== 'running') return t('Start the server to save the running game.');
    return server.runtime.adminConnected ? null : t('Waiting for the Admin Port connection…');
  });

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (busy || blocker !== null || !stem || invalid) return;
    busy = true;
    failure = null;
    try {
      const file = await saveNow(server.id, stem);
      name = '';
      toasts.success(t('Game saved'), file.path);
      onsaved();
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
    } finally {
      busy = false;
    }
  }
</script>

<Card title={t('Save now')} description={t('Write the running game to a savegame')}>
  <form class="space-y-2 p-4 sm:p-5" novalidate onsubmit={submit}>
    <label for="{id}-name" class="block text-sm font-medium text-fg-soft">{t('Save name')}</label>
    <div class="flex flex-wrap gap-2">
      <input
        id="{id}-name"
        type="text"
        class="input flex-1 basis-40 font-mono"
        placeholder="checkpoint-1965"
        autocomplete="off"
        spellcheck="false"
        aria-invalid={invalid !== undefined}
        aria-describedby="{id}-help"
        disabled={busy || blocker !== null}
        bind:value={name}
        oninput={() => (failure = null)}
      />
      <button
        type="submit"
        class="btn btn-primary"
        title={blocker ?? undefined}
        disabled={busy || blocker !== null || !stem || invalid !== undefined}
      >
        {#if busy}
          <LoaderCircle class="size-4 animate-spin" />
          {t('Saving…')}
        {:else}
          <Save class="size-4" />
          {t('Save Now')}
        {/if}
      </button>
    </div>
    <p
      id="{id}-help"
      class="text-xs break-words {failure || invalid
        ? 'text-danger-fg'
        : replaces
          ? 'text-warn-fg'
          : 'text-subtle'}"
      role={failure ? 'alert' : undefined}
    >
      {failure ??
        invalid ??
        blocker ??
        (replaces
          ? t('Replaces the existing {file}.', { file: `${stem}.sav` })
          : t('The .sav extension is added for you.'))}
    </p>
  </form>
</Card>
