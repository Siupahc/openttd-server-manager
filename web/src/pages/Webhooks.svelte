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
  import { t } from '../lib/i18n.svelte';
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
      toasts.success(enabled ? t('Webhook enabled') : t('Webhook disabled'), webhook.name);
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Could not change {name}', { name: webhook.name }), errorMessage(error));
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
      if (result.ok) toasts.success(t('Test delivered to {name}', { name: webhook.name }), detail);
      else {
        toasts.error(
          t('Test of {name} failed', { name: webhook.name }),
          result.error ? `${detail} · ${result.error}` : detail,
        );
      }
      session.changed();
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Could not test {name}', { name: webhook.name }), errorMessage(error));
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
      toasts.success(t('Webhook deleted'), target.name);
      session.apply((current) => ({
        ...current,
        webhooks: current.webhooks.filter((webhook) => webhook.id !== target.id),
      }));
      session.changed();
    } catch (error) {
      if (!isUnauthorized(error)) toasts.error(t('Could not delete {name}', { name: target.name }), errorMessage(error));
    } finally {
      busy = false;
      deleting = null;
    }
  }
</script>

<div class="space-y-4">
  <div class="flex flex-wrap items-center justify-between gap-3">
    <p class="max-w-2xl text-sm text-muted">
      {t('Get notified in Discord, Slack or your own service when something happens on your servers.')}
    </p>
    <button type="button" class="btn btn-primary" disabled={session.data === null} onclick={() => (editing = { webhook: null })}>
      <Plus class="size-4" />
      {t('New webhook')}
    </button>
  </div>

  {#if session.error}
    <Alert title={session.data ? t('The list may be out of date') : t('Could not load the webhooks')}>
      {session.error}
      <button type="button" class="ml-2 underline underline-offset-2" onclick={() => session.load()}>
        {t('Retry')}
      </button>
    </Alert>
  {/if}

  <Card title={t('Webhooks')} description={t('Updated live')}>
    {#snippet actions()}
      <button
        type="button"
        class="btn btn-secondary !px-2 !py-1.5"
        aria-label={t('Refresh the list')}
        title={t('Refresh')}
        disabled={session.loading}
        onclick={() => session.load()}
      >
        <RefreshCw class="size-3.5 {session.loading ? 'animate-spin' : ''}" />
      </button>
    {/snippet}

    {#if session.data === null}
      <p class="flex items-center justify-center gap-2 py-10 text-sm text-subtle" role="status">
        {#if session.loading}
          <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
          {t('Loading webhooks…')}
        {:else}
          {t('The webhooks are not available.')}
        {/if}
      </p>
    {:else if webhooks.length === 0}
      <div class="px-4 py-10 text-center text-sm text-subtle">
        <Bell class="mx-auto mb-2 size-6 text-faint" />
        {t('No webhook configured yet.')}
      </div>
    {:else}
      <ul class="divide-y divide-line/70">
        {#each webhooks as webhook (webhook.id)}
          {@const format = WEBHOOK_FORMATS[webhook.format]}
          {@const scope = webhook.serverId ? servers.byId(webhook.serverId) : undefined}
          <li class="space-y-2 px-4 py-4 sm:px-5">
            <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
              <span id="webhook-{webhook.id}-name" class="min-w-0 flex-1 basis-48 text-sm font-medium break-words text-fg-strong">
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
                  {t('Test')}
                </button>
                <button type="button" class="btn btn-secondary !px-2 !py-1.5" aria-label={t('Edit {name}', { name: webhook.name })} title={t('Edit')} onclick={() => (editing = { webhook })}>
                  <Pencil class="size-3.5" />
                </button>
                <button type="button" class="btn btn-secondary !px-2 !py-1.5 !text-danger-fg" aria-label={t('Delete {name}', { name: webhook.name })} title={t('Delete')} disabled={busy} onclick={() => (deleting = webhook)}>
                  <Trash2 class="size-3.5" />
                </button>
              </div>
            </div>

            <div class="flex flex-wrap items-center gap-1.5">
              <span class="badge {format.classes}">{t(format.label)}</span>
              {#if webhook.hasSecret}
                <span class="badge !tone-ok" title={t('Deliveries are signed')}>
                  <ShieldCheck class="size-3" />
                  HMAC
                </span>
              {/if}
              {#if !webhook.serverId}
                <span class="badge">{t('All servers')}</span>
              {:else if scope}
                <a href={serverHref(scope.id)} use:link class="badge max-w-48 hover:border-accent/50 hover:text-accent-fg">
                  <span class="truncate">{scope.name}</span>
                </a>
              {:else}
                <span class="badge !text-subtle">{servers.hydrated ? t('Deleted server') : t('One server')}</span>
              {/if}
            </div>

            <ul class="flex flex-wrap gap-1" aria-label={t('Subscribed events')}>
              {#each webhook.events as event (event)}
                <li class="rounded-pill border border-line bg-canvas px-2 py-0.5 text-xs text-muted" title={event}>
                  {eventLabel(event)}
                </li>
              {/each}
            </ul>

            <div class="flex flex-wrap items-center gap-2 text-xs text-subtle">
              {t('Last delivery')}
              {#if webhook.lastSentAt}
                <span class="badge {deliverySucceeded(webhook)
                    ? '!tone-ok'
                    : '!tone-danger'}">
                  {statusLabel(webhook.lastStatus)}
                </span>
                <time datetime={webhook.lastSentAt} title={formatDateTime(webhook.lastSentAt)}>
                  {formatRelative(webhook.lastSentAt, now())}
                </time>
              {:else}
                <span class="badge !text-subtle">{t('Never sent')}</span>
              {/if}
            </div>
            {#if webhook.lastError}
              <p class="font-mono text-xs break-all text-danger-fg">{webhook.lastError}</p>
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
    title={t('Delete “{name}”?', { name: deleting.name })}
    confirmLabel={t('Delete webhook')}
    {busy}
    onconfirm={confirmDelete}
    oncancel={() => {
      if (!busy) deleting = null;
    }}
  >
    <p>{t('No further notifications are sent to it. This cannot be undone.')}</p>
  </ConfirmModal>
{/if}
