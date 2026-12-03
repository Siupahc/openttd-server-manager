<script lang="ts">
  import Bell from '@lucide/svelte/icons/bell';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Pencil from '@lucide/svelte/icons/pencil';
  import Plus from '@lucide/svelte/icons/plus';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Send from '@lucide/svelte/icons/send';
  import ShieldCheck from '@lucide/svelte/icons/shield-check';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import { onMount } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import Alert from '../components/Alert.svelte';
  import Card from '../components/Card.svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Switch from '../components/Switch.svelte';
  import WebhookModal from '../components/WebhookModal.svelte';
  import { deleteWebhook, testWebhook, updateWebhook, type Webhook } from '../lib/api';
  import { now } from '../lib/clock';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatDateTime, formatLatency, formatRelative } from '../lib/format';
  import { link, serverHref } from '../lib/router.svelte';
  import { servers } from '../lib/servers.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import {
    deliverySucceeded,
    eventLabel,
    statusLabel,
    WEBHOOK_FORMATS,
    webhooksResource,
  } from '../lib/webhooks';

  const session = webhooksResource();

  /** `webhook` is `null` while creating one. */
  let editing = $state.raw<{ webhook: Webhook | null } | null>(null);
  let deleting = $state.raw<Webhook | null>(null);
  let busy = $state(false);
  const testing = new SvelteSet<string>();
  const toggling = new SvelteSet<string>();

  const webhooks = $derived(session.data?.webhooks ?? []);

  onMount(() => session.start());

  function replace(next: Webhook): void {
    session.apply((current) => ({
      ...current,
      webhooks: current.webhooks.map((webhook) => (webhook.id === next.id ? next : webhook)),
    }));
  }

  async function setEnabled(webhook: Webhook, enabled: boolean): Promise<void> {
    if (toggling.has(webhook.id)) return;
    toggling.add(webhook.id);
    try {
      replace(await updateWebhook(webhook.id, { enabled }));
      toasts.success(enabled ? 'Webhook enabled' : 'Webhook disabled', webhook.name);
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not change ${webhook.name}`, errorMessage(error));
    } finally {
      toggling.delete(webhook.id);
    }
  }

  async function test(webhook: Webhook): Promise<void> {
    if (testing.has(webhook.id)) return;
    testing.add(webhook.id);
    try {
      const result = await testWebhook(webhook.id);
      const detail = `${statusLabel(result.statusCode)} · ${formatLatency(result.durationMs)}`;
      if (result.ok) toasts.success(`Test delivered to ${webhook.name}`, detail);
      else {
        toasts.error(`Test of ${webhook.name} failed`, result.error ? `${detail} · ${result.error}` : detail);
      }
      session.changed();
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not test ${webhook.name}`, errorMessage(error));
    } finally {
      testing.delete(webhook.id);
    }
  }

  async function confirmDelete(): Promise<void> {
    if (!deleting || busy) return;
    const target = deleting;
    busy = true;
    try {
      await deleteWebhook(target.id);
      toasts.success('Webhook deleted', target.name);
      session.apply((current) => ({
        ...current,
        webhooks: current.webhooks.filter((webhook) => webhook.id !== target.id),
      }));
      session.changed();
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(`Could not delete ${target.name}`, errorMessage(error));
    } finally {
      busy = false;
      deleting = null;
    }
  }
</script>

<div class="space-y-4">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <p class="max-w-2xl text-sm text-zinc-400">
      Get notified in Discord, Slack or your own service when something happens on your servers.
    </p>
    <button type="button" class="btn btn-primary" disabled={session.data === null} onclick={() => (editing = { webhook: null })}>
      <Plus class="size-4" />
      New webhook
    </button>
  </div>

  {#if session.error}
    <Alert title={session.data ? 'The list may be out of date' : 'Could not load the webhooks'}>
      {session.error}
      <button type="button" class="ml-2 underline underline-offset-2" onclick={() => session.load()}>
        Retry
      </button>
    </Alert>
  {/if}

  <Card title="Webhooks" description="Updated live">
    {#snippet actions()}
      <button
        type="button"
        class="btn btn-secondary !px-2 !py-1.5"
        aria-label="Refresh the list"
        title="Refresh"
        disabled={session.loading}
        onclick={() => session.load()}
      >
        <RefreshCw class="size-3.5 {session.loading ? 'animate-spin' : ''}" />
      </button>
    {/snippet}

    {#if session.data === null}
      <p class="flex items-center justify-center gap-2 py-10 text-sm text-zinc-500" role="status">
        {#if session.loading}
          <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
          Loading webhooks…
        {:else}
          The webhooks are not available.
        {/if}
      </p>
    {:else if webhooks.length === 0}
      <div class="px-4 py-10 text-center text-sm text-zinc-500">
        <Bell class="mx-auto mb-2 size-6 text-zinc-700" />
        No webhook configured yet.
      </div>
    {:else}
      <ul class="divide-y divide-zinc-800/70">
        {#each webhooks as webhook (webhook.id)}
          {@const format = WEBHOOK_FORMATS[webhook.format]}
          {@const scope = webhook.serverId ? servers.byId(webhook.serverId) : undefined}
          <li class="space-y-2 px-4 py-4 sm:px-5">
            <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
              <span id="webhook-{webhook.id}-name" class="min-w-0 flex-1 basis-48 text-sm font-medium break-words text-zinc-100">
                {webhook.name}
              </span>
              <Switch
                labelledby="webhook-{webhook.id}-name"
                checked={webhook.enabled}
                disabled={toggling.has(webhook.id)}
                onchange={(enabled) => setEnabled(webhook, enabled)}
              />
              <div class="flex items-center gap-1.5">
                <button type="button" class="btn btn-secondary !px-2.5 !py-1 text-xs" disabled={testing.has(webhook.id)} onclick={() => test(webhook)}>
                  {#if testing.has(webhook.id)}
                    <LoaderCircle class="size-3.5 animate-spin" />
                  {:else}
                    <Send class="size-3.5" />
                  {/if}
                  Test
                </button>
                <button type="button" class="btn btn-secondary !px-2 !py-1.5" aria-label="Edit {webhook.name}" title="Edit" onclick={() => (editing = { webhook })}>
                  <Pencil class="size-3.5" />
                </button>
                <button type="button" class="btn btn-secondary !px-2 !py-1.5 !text-rose-300" aria-label="Delete {webhook.name}" title="Delete" disabled={busy} onclick={() => (deleting = webhook)}>
                  <Trash2 class="size-3.5" />
                </button>
              </div>
            </div>

            <div class="flex flex-wrap items-center gap-1.5">
              <span class="badge {format.classes}">{format.label}</span>
              {#if webhook.hasSecret}
                <span class="badge !border-emerald-500/30 !bg-emerald-500/10 !text-emerald-300" title="Deliveries are signed">
                  <ShieldCheck class="size-3" />
                  HMAC
                </span>
              {/if}
              {#if !webhook.serverId}
                <span class="badge">All servers</span>
              {:else if scope}
                <a href={serverHref(scope.id)} use:link class="badge max-w-48 hover:border-emerald-500/50 hover:text-emerald-300">
                  <span class="truncate">{scope.name}</span>
                </a>
              {:else}
                <span class="badge !text-zinc-500">{servers.hydrated ? 'Deleted server' : 'One server'}</span>
              {/if}
            </div>

            <ul class="flex flex-wrap gap-1" aria-label="Subscribed events">
              {#each webhook.events as event (event)}
                <li class="rounded-full border border-zinc-800 bg-zinc-950 px-2 py-0.5 text-xs text-zinc-400" title={event}>
                  {eventLabel(event)}
                </li>
              {/each}
            </ul>

            <div class="flex flex-wrap items-center gap-2 text-xs text-zinc-500">
              Last delivery
              {#if webhook.lastSentAt}
                <span class="badge {deliverySucceeded(webhook)
                    ? '!border-emerald-500/30 !bg-emerald-500/10 !text-emerald-300'
                    : '!border-rose-500/30 !bg-rose-500/10 !text-rose-300'}">
                  {statusLabel(webhook.lastStatus)}
                </span>
                <time datetime={webhook.lastSentAt} title={formatDateTime(webhook.lastSentAt)}>
                  {formatRelative(webhook.lastSentAt, now())}
                </time>
              {:else}
                <span class="badge !text-zinc-500">Never sent</span>
              {/if}
            </div>
            {#if webhook.lastError}
              <p class="font-mono text-xs break-all text-rose-300">{webhook.lastError}</p>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
  </Card>
</div>

{#if editing}
  <WebhookModal
    webhook={editing.webhook}
    supportedEvents={session.data?.supportedEvents ?? []}
    onsaved={() => void session.load()}
    onclose={() => (editing = null)}
  />
{/if}

{#if deleting}
  <ConfirmModal
    title="Delete “{deleting.name}”?"
    confirmLabel="Delete webhook"
    {busy}
    onconfirm={confirmDelete}
    oncancel={() => {
      if (!busy) deleting = null;
    }}
  >
    <p>No further notifications are sent to it. This cannot be undone.</p>
  </ConfirmModal>
{/if}
