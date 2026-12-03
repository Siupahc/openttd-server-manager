<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import { untrack } from 'svelte';
  import {
    createWebhook,
    updateWebhook,
    type CreateWebhookRequest,
    type UpdateWebhookRequest,
    type Webhook,
    type WebhookFormat,
  } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { servers } from '../lib/servers.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import {
    ALL_EVENTS,
    checkWebhookName,
    checkWebhookSecret,
    checkWebhookUrl,
    eventLabel,
    groupEvents,
    WEBHOOK_FORMATS,
  } from '../lib/webhooks';
  import Alert from './Alert.svelte';
  import FormField from './FormField.svelte';
  import PasswordInput from './PasswordInput.svelte';
  import PillGroup from './PillGroup.svelte';
  import Switch from './Switch.svelte';

  interface Props {
    /** The webhook to edit, `null` to create one. */
    webhook: Webhook | null;
    supportedEvents: readonly string[];
    onsaved: () => void;
    onclose: () => void;
  }

  let { webhook, supportedEvents, onsaved, onclose }: Props = $props();

  const id = $props.id();

  // The form is a copy: live updates must not overwrite what is being typed.
  const original = untrack(() => webhook);
  let name = $state(original?.name ?? '');
  let url = $state(original?.url ?? '');
  let format = $state<WebhookFormat>(original?.format ?? 'generic');
  let secret = $state('');
  let removeSecret = $state(false);
  let serverId = $state(original?.serverId ?? '');
  let events = $state.raw<readonly string[]>(original?.events ?? [ALL_EVENTS]);
  let enabled = $state(original?.enabled ?? true);
  let busy = $state(false);
  let submitted = $state(false);
  let failure = $state<string | null>(null);

  const formats = (Object.keys(WEBHOOK_FORMATS) as WebhookFormat[]).map((value) => ({
    value,
    label: WEBHOOK_FORMATS[value].label,
  }));

  const all = $derived(events.includes(ALL_EVENTS));
  /** Includes patterns the webhook already has that are not offered, so they survive an edit. */
  const groups = $derived(
    groupEvents([...new Set([...supportedEvents, ...(original?.events ?? [])])]),
  );
  const unknownServer = $derived(serverId !== '' && !servers.byId(serverId));
  const nameError = $derived(checkWebhookName(name));
  const urlError = $derived(checkWebhookUrl(url));
  const secretError = $derived(format === 'generic' ? checkWebhookSecret(secret) : undefined);
  const eventsError = $derived(events.length === 0 ? 'Select at least one event.' : undefined);

  function toggle(selected: readonly string[], on: boolean): void {
    const rest = events.filter((event) => !selected.includes(event));
    events = on ? [...rest, ...selected] : rest;
  }

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    submitted = true;
    if (busy || nameError || urlError || secretError || eventsError) return;
    const request: CreateWebhookRequest = {
      name: name.trim(),
      url: url.trim(),
      format,
      events: all ? [ALL_EVENTS] : [...events],
      serverId,
      enabled,
    };
    busy = true;
    failure = null;
    try {
      if (original) {
        const update: UpdateWebhookRequest = { ...request };
        // Omitted keeps the secret; only the generic format signs with one.
        if (format !== 'generic' || removeSecret) update.secret = '';
        else if (secret) update.secret = secret;
        await updateWebhook(original.id, update);
        toasts.success('Webhook updated', request.name);
      } else {
        if (format === 'generic' && secret) request.secret = secret;
        await createWebhook(request);
        toasts.success('Webhook created', request.name);
      }
      onsaved();
      onclose();
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
    } finally {
      busy = false;
    }
  }

  /** A native modal dialog brings focus trapping and an inert background. */
  function showModal(dialog: HTMLDialogElement): () => void {
    dialog.showModal();
    return () => dialog.close();
  }
</script>

<dialog
  {@attach showModal}
  aria-labelledby="{id}-title"
  class="m-auto max-h-[calc(100%-2rem)] w-[calc(100%-2rem)] max-w-2xl overflow-y-auto rounded-2xl border border-zinc-700 bg-zinc-900 p-0 text-zinc-200 shadow-2xl backdrop:bg-black/70"
  oncancel={(event) => {
    event.preventDefault();
    if (!busy) onclose();
  }}
  {onclose}
>
  <form novalidate onsubmit={submit}>
    <div class="space-y-4 p-5">
      <h2 id="{id}-title" class="text-base font-semibold text-zinc-50">
        {original ? 'Edit webhook' : 'New webhook'}
      </h2>

      <FormField id="{id}-name" label="Name" error={submitted ? nameError : undefined}>
        <input id="{id}-name" type="text" class="input" autocomplete="off" disabled={busy} aria-invalid={submitted && nameError !== undefined} aria-describedby="{id}-name-help" bind:value={name} />
      </FormField>

      <FormField id="{id}-url" label="URL" error={submitted ? urlError : undefined}>
        <input id="{id}-url" type="url" class="input font-mono" autocomplete="off" spellcheck="false" placeholder="https://example.com/hook" disabled={busy} aria-invalid={submitted && urlError !== undefined} aria-describedby="{id}-url-help" bind:value={url} />
      </FormField>

      <div class="space-y-1">
        <p class="text-sm font-medium text-zinc-300">Format</p>
        <PillGroup label="Payload format" variant="segmented" options={formats} value={format} onselect={(next) => (format = next)} />
      </div>

      {#if format === 'generic'}
        <div>
          <FormField
            id="{id}-secret"
            label="HMAC secret"
            optional
            error={secretError}
            hint={original?.hasSecret
              ? 'Leave empty to keep the current secret.'
              : 'Signs each delivery so the receiver can verify it.'}
          >
            <PasswordInput id="{id}-secret" autocomplete="new-password" disabled={busy || removeSecret} invalid={secretError !== undefined} placeholder={original?.hasSecret ? 'Unchanged' : ''} bind:value={secret} />
          </FormField>
          {#if original?.hasSecret}
            <label class="mt-1 flex cursor-pointer items-center gap-2 text-sm text-zinc-300">
              <input type="checkbox" class="checkbox" disabled={busy} bind:checked={removeSecret} onchange={() => (secret = '')} />
              Remove the current secret
            </label>
          {/if}
        </div>
      {:else if original?.hasSecret}
        <p class="text-xs text-amber-300">Saving with this format removes the HMAC secret.</p>
      {/if}

      <FormField id="{id}-scope" label="Scope">
        <select id="{id}-scope" class="input" disabled={busy} aria-describedby="{id}-scope-help" bind:value={serverId}>
          <option value="">All servers</option>
          {#each servers.list as server (server.id)}
            <option value={server.id}>{server.name}</option>
          {/each}
          {#if unknownServer}
            <option value={serverId}>Unknown server ({serverId})</option>
          {/if}
        </select>
      </FormField>

      <fieldset class="space-y-3" disabled={busy}>
        <legend class="mb-2 text-sm font-medium text-zinc-300">Events</legend>
        <label class="flex cursor-pointer items-center gap-2 text-sm text-zinc-200">
          <input type="checkbox" class="checkbox" checked={all} onchange={(event) => (events = event.currentTarget.checked ? [ALL_EVENTS] : [])} />
          All events <code class="font-mono text-xs text-zinc-500">*</code>
        </label>
        {#if !all}
          <div class="grid gap-3 sm:grid-cols-2">
            {#each groups as group (group.id)}
              {@const count = group.events.filter((event) => events.includes(event)).length}
              <div class="space-y-1.5 rounded-lg border border-zinc-800 p-3">
                <label class="flex cursor-pointer items-center gap-2 text-sm font-medium text-zinc-200">
                  <input
                    type="checkbox"
                    class="checkbox"
                    checked={count === group.events.length}
                    indeterminate={count > 0 && count < group.events.length}
                    onchange={(event) => toggle(group.events, event.currentTarget.checked)}
                  />
                  {group.label}
                </label>
                {#each group.events as item (item)}
                  <label class="flex cursor-pointer items-center gap-2 pl-6 text-xs text-zinc-400">
                    <input type="checkbox" class="checkbox" checked={events.includes(item)} onchange={(event) => toggle([item], event.currentTarget.checked)} />
                    {eventLabel(item)}
                  </label>
                {/each}
              </div>
            {/each}
          </div>
        {/if}
        {#if submitted && eventsError}
          <p class="text-xs text-rose-300" role="alert">{eventsError}</p>
        {/if}
      </fieldset>

      <div class="flex items-center justify-between gap-4">
        <p id="{id}-enabled" class="text-sm font-medium text-zinc-200">Enabled</p>
        <Switch labelledby="{id}-enabled" checked={enabled} disabled={busy} onchange={(next) => (enabled = next)} />
      </div>

      {#if failure}
        <Alert title="Could not save the webhook">{failure}</Alert>
      {/if}
    </div>

    <div class="flex flex-wrap justify-end gap-2 border-t border-zinc-800 px-5 py-3">
      <button type="button" class="btn btn-secondary" disabled={busy} onclick={onclose}>Cancel</button>
      <button type="submit" class="btn btn-primary" disabled={busy}>
        {#if busy}
          <LoaderCircle class="size-4 animate-spin" />
        {/if}
        {original ? 'Save changes' : 'Create webhook'}
      </button>
    </div>
  </form>
</dialog>
