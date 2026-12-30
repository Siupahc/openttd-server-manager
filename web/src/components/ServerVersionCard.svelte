<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Save from '@lucide/svelte/icons/save';
  import { onMount } from 'svelte';
  import type { ServerView } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { t } from '../lib/i18n.svelte';
  import { link } from '../lib/router.svelte';
  import { saveMetadata } from '../lib/server-actions';
  import { isActive } from '../lib/server-meta';
  import { toasts } from '../lib/toasts.svelte';
  import {
    defaultVersionLabel,
    flavorOf,
    formatVersionLabel,
    installedDefault,
    versionsResource,
  } from '../lib/versions.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import VersionOptions from './VersionOptions.svelte';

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
  /**
   * Following the default binary is only offered while the default release is
   * not installed, or to a server that still does: otherwise servers stay pinned.
   */
  const offerDefault = $derived(pinned === '' || selected === '' || installedDefault(versions.data) === '');
  /** The release the selection would run; `server.effectiveVersion` is the saved one. */
  const selectedVersion = $derived(
    selected !== '' ? selected : (versions.data?.defaultVersion ?? (pinned === '' ? server.effectiveVersion : '')),
  );
  const selectedFlavor = $derived(flavorOf(selectedVersion));
  /** Every release has its own settings. */
  const releaseChange = $derived(dirty && selectedVersion !== server.effectiveVersion);
  const toVanilla = $derived(releaseChange && server.flavor === 'jgrpp' && selectedFlavor === 'vanilla');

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
      const changesRelease = releaseChange;
      await saveMetadata(server.id, { openttdVersion: selected });
      draft = null;
      const details = [
        isActive(server.runtime.state) ? t('Restart the server to switch.') : '',
        changesRelease ? t('The guided settings now follow the new version.') : '',
      ].filter(Boolean);
      toasts.success(t('OpenTTD version saved'), details.length > 0 ? details.join(' ') : undefined);
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
    } finally {
      saving = false;
    }
  }
</script>

<Card title={t('OpenTTD version')} description={t('The release this server runs')}>
  <form class="space-y-3 p-4 sm:p-5" onsubmit={save}>
    <div class="flex flex-wrap items-center gap-2">
      <label for="{id}-version" class="sr-only">{t('OpenTTD version')}</label>
      <select
        id="{id}-version"
        class="input !w-auto flex-1 basis-56"
        aria-invalid={missing}
        aria-describedby="{id}-help"
        disabled={saving}
        bind:value={() => selected, (next: string) => (draft = next)}
      >
        <VersionOptions
          {installed}
          bundledVersion={versions.data?.bundledVersion}
          defaultLabel={offerDefault ? defaultVersionLabel(versions.data) : null}
          unlisted={unlisted
            ? {
                value: selected,
                label: missing
                  ? t('{version} (not installed)', { version: formatVersionLabel(selected) })
                  : formatVersionLabel(selected),
              }
            : null}
        />
      </select>
      <span
        class="badge shrink-0 {selectedFlavor === 'jgrpp' ? '!tone-special' : ''}"
        title={selectedFlavor === 'jgrpp' ? "JGR's Patch Pack" : t('Vanilla OpenTTD')}
      >
        {selectedFlavor === 'jgrpp' ? 'JGRPP' : t('Vanilla')}
      </span>
      {#if dirty}
        <button type="button" class="btn btn-secondary" disabled={saving} onclick={discard}>{t('Discard')}</button>
        <button type="submit" class="btn btn-primary" disabled={saving || missing}>
          {#if saving}
            <LoaderCircle class="size-4 animate-spin" />
          {:else}
            <Save class="size-4" />
          {/if}
          {t('Save version')}
        </button>
      {/if}
    </div>

    <p id="{id}-help" class="text-xs {missing ? 'text-warn-fg' : 'text-subtle'}">
      {#if missing}
        {t('{version} is not installed. Install it again or pick another version.', {
          version: formatVersionLabel(selected),
        })}
      {:else}
        {t('Savegames made by a newer release cannot be loaded by an older one.')}
      {/if}
      <a href="/system" use:link class="text-accent-fg underline underline-offset-2">{t('Manage versions')}</a>
    </p>

    {#if toVanilla}
      <Alert tone="warn" title={t('Switching from JGRPP to Vanilla OpenTTD')}>
        {t('Savegames created by JGRPP cannot be loaded by Vanilla OpenTTD. Also clear any JGRPP-only startup save.')}
      </Alert>
    {/if}
    {#if releaseChange}
      <p class="text-xs text-subtle">
        {t(
          'The guided settings will update to match {version} once saved. Settings it does not have stay in the configuration files, without effect.',
          { version: formatVersionLabel(selectedVersion) },
        )}
      </p>
    {/if}

    {#if versions.error}
      <Alert tone="warn" title={t('Could not list the installed versions')}>{versions.error}</Alert>
    {/if}
    {#if failure}
      <Alert title={t('Could not save')}>{failure}</Alert>
    {/if}
  </form>
</Card>
