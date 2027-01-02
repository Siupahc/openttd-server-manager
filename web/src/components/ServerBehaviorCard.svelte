<script lang="ts">
  import Check from '@lucide/svelte/icons/check';
  import Copy from '@lucide/svelte/icons/copy';
  import ExternalLink from '@lucide/svelte/icons/external-link';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Save from '@lucide/svelte/icons/save';
  import { onDestroy } from 'svelte';
  import type { ServerView, UpdateServerRequest } from '../lib/api';
  import { copyText } from '../lib/clipboard';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { utf8Length } from '../lib/format';
  import { msg, t } from '../lib/i18n.svelte';
  import { publicStatusHref } from '../lib/router.svelte';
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
      label: msg('Auto-start when the manager boots'),
      hint: msg('The server is launched together with the container.'),
    },
    {
      key: 'autoRestart',
      label: msg('Auto-restart on crash'),
      hint: msg('Brings the server back after an unexpected exit.'),
    },
    {
      key: 'publicStatus',
      label: msg('Public status page'),
      hint: msg(
        "Share a read-only page with the server's name, description, address, map, game date, players and companies, without requiring a login. No player IPs or admin controls are exposed.",
      ),
    },
  ] as const;

  const id = $props.id();

  // Only edited fields are held here; the others follow the live server.
  let draft = $state<{
    description?: string;
    publicHost?: string;
    autoStart?: boolean;
    autoRestart?: boolean;
    publicStatus?: boolean;
  }>({});
  let saving = $state(false);
  let failure = $state<string | null>(null);

  const description = $derived(draft.description ?? server.description);
  const descriptionBytes = $derived(utf8Length(description.trim()));
  const tooLong = $derived(descriptionBytes > DESCRIPTION_BYTES);
  const publicHost = $derived(draft.publicHost ?? server.publicHost);

  // Shown once the page is enabled and saved, whatever is being edited.
  const statusUrl = $derived(`${window.location.origin}${publicStatusHref(server.id)}`);
  let linkCopied = $state(false);
  let linkTimer: ReturnType<typeof setTimeout> | undefined;
  onDestroy(() => clearTimeout(linkTimer));

  async function copyLink(): Promise<void> {
    if (!(await copyText(statusUrl))) {
      toasts.error(t('Could not copy'), t('The status page is at {url}', { url: statusUrl }));
      return;
    }
    toasts.success(t('Link copied'), statusUrl);
    linkCopied = true;
    clearTimeout(linkTimer);
    linkTimer = setTimeout(() => (linkCopied = false), 1_500);
  }

  const changes = $derived.by((): UpdateServerRequest => {
    const request: UpdateServerRequest = {};
    if (draft.description !== undefined && draft.description.trim() !== server.description) {
      request.description = draft.description.trim();
    }
    if (draft.publicHost !== undefined && draft.publicHost.trim() !== server.publicHost) {
      request.publicHost = draft.publicHost.trim();
    }
    if (draft.autoStart !== undefined && draft.autoStart !== server.autoStart) {
      request.autoStart = draft.autoStart;
    }
    if (draft.autoRestart !== undefined && draft.autoRestart !== server.autoRestart) {
      request.autoRestart = draft.autoRestart;
    }
    if (draft.publicStatus !== undefined && draft.publicStatus !== server.publicStatus) {
      request.publicStatus = draft.publicStatus;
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
      toasts.success(t('Server behavior saved'));
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
    } finally {
      saving = false;
    }
  }
</script>

<Card title={t('Server behavior')} description={t('How the manager treats this server')}>
  <form class="space-y-4 p-4 sm:p-5" novalidate onsubmit={save}>
    <div>
      <label for="{id}-description" class="mb-1 block text-sm font-medium text-fg-soft">{t('Description')}</label>
      <textarea
        id="{id}-description"
        class="input resize-y"
        rows="2"
        aria-invalid={tooLong}
        aria-describedby="{id}-description-help"
        disabled={saving}
        bind:value={() => description, (next: string) => (draft.description = next)}
      ></textarea>
      <p id="{id}-description-help" class="mt-1 text-xs {tooLong ? 'text-danger-fg' : 'text-subtle'}">
        {t('Shown in this control panel and, if enabled, on the public status page. {used} / {limit} bytes.', {
          used: descriptionBytes,
          limit: DESCRIPTION_BYTES,
        })}
      </p>
    </div>

    <div>
      <label for="{id}-public-host" class="mb-1 block text-sm font-medium text-fg-soft">{t('Public hostname or IP')}</label>
      <input
        id="{id}-public-host"
        type="text"
        class="input font-mono"
        placeholder="ottd.example.com"
        autocomplete="off"
        autocapitalize="off"
        spellcheck="false"
        aria-describedby="{id}-public-host-help"
        disabled={saving}
        bind:value={() => publicHost, (next: string) => (draft.publicHost = next)}
      />
      <p id="{id}-public-host-help" class="mt-1 text-xs text-subtle">
        {t("Used in Copy invite and the public status page, without port. Leave empty to use the panel's hostname.")}
      </p>
    </div>

    {#each TOGGLES as toggle (toggle.key)}
      <div class="flex items-start justify-between gap-4">
        <div class="min-w-0 text-sm">
          <p id="{id}-{toggle.key}" class="font-medium text-fg">{t(toggle.label)}</p>
          <p id="{id}-{toggle.key}-help" class="text-xs text-subtle">{t(toggle.hint)}</p>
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

    {#if server.publicStatus}
      <div class="sunken space-y-2 rounded-lg p-3">
        <p class="label text-subtle">{t('Shareable link')}</p>
        <div class="flex flex-wrap items-center gap-2">
          <code class="min-w-0 flex-1 overflow-x-auto font-mono text-xs whitespace-nowrap text-fg">{statusUrl}</code>
          <button type="button" class="btn btn-secondary !px-2 !py-1 text-xs" onclick={copyLink}>
            {#if linkCopied}
              <Check class="size-3.5 text-ok-fg" />
            {:else}
              <Copy class="size-3.5" />
            {/if}
            {t('Copy link')}
          </button>
          <a
            class="btn btn-secondary !px-2 !py-1 text-xs"
            href={statusUrl}
            target="_blank"
            rel="noopener"
          >
            <ExternalLink class="size-3.5" />
            {t('Open')}
          </a>
        </div>
      </div>
    {/if}

    {#if failure}
      <Alert title={t('Could not save')}>{failure}</Alert>
    {/if}

    {#if dirty}
      <div class="flex flex-wrap justify-end gap-2 border-t border-line pt-3">
        <button type="button" class="btn btn-secondary" disabled={saving} onclick={discard}>{t('Discard')}</button>
        <button type="submit" class="btn btn-primary" disabled={saving || tooLong}>
          {#if saving}
            <LoaderCircle class="size-4 animate-spin" />
          {:else}
            <Save class="size-4" />
          {/if}
          {t('Save behavior')}
        </button>
      </div>
    {/if}
  </form>
</Card>
