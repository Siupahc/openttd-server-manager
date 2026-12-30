<script lang="ts">
  import Check from '@lucide/svelte/icons/check';
  import Copy from '@lucide/svelte/icons/copy';
  import Eye from '@lucide/svelte/icons/eye';
  import EyeOff from '@lucide/svelte/icons/eye-off';
  import KeyRound from '@lucide/svelte/icons/key-round';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import { onDestroy } from 'svelte';
  import { adminToolEnv, gameTag } from '../lib/admin-access';
  import { getAdminAccess, rotateAdminPassword, type AdminAccess, type ServerView } from '../lib/api';
  import { copyText } from '../lib/clipboard';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { rich, t } from '../lib/i18n.svelte';
  import { saveMetadata } from '../lib/server-actions';
  import { isActive } from '../lib/server-meta';
  import { toasts } from '../lib/toasts.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import ConfirmModal from './ConfirmModal.svelte';
  import Switch from './Switch.svelte';

  /** The parent recreates this component when the server id changes. */
  let { server }: { server: ServerView } = $props();

  const METRICS_URL = 'https://github.com/petrleocompel/openttd-metrics';
  const MASK = '•'.repeat(16);

  const id = $props.id();

  let saving = $state(false);
  let loading = $state(false);
  let rotating = $state(false);
  let confirmRotate = $state(false);
  let failure = $state<string | null>(null);
  /** Only held while the card is open: the password is fetched on request. */
  let access = $state<AdminAccess | null>(null);
  let revealed = $state(false);
  let copied = $state<'password' | 'env' | null>(null);
  let copiedTimer: ReturnType<typeof setTimeout> | undefined;
  onDestroy(() => clearTimeout(copiedTimer));

  const active = $derived(isActive(server.runtime.state));
  const host = $derived(server.publicHost || window.location.hostname);
  const env = $derived(
    adminToolEnv({
      host,
      port: access?.port ?? server.adminPort ?? 0,
      password: access?.password ?? '',
      tag: gameTag(server.name),
      serverId: server.id,
    }),
  );
  const shownEnv = $derived(access && !revealed ? env.replace(access.password, MASK) : env);

  // Credentials of an access that was switched off are not kept around.
  $effect(() => {
    if (!server.adminAccess) {
      access = null;
      revealed = false;
    }
  });

  async function toggle(enabled: boolean): Promise<void> {
    if (saving) return;
    saving = true;
    failure = null;
    try {
      await saveMetadata(server.id, { adminAccess: enabled });
      toasts.success(enabled ? t('Admin port access enabled') : t('Admin port access disabled'));
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
    } finally {
      saving = false;
    }
  }

  async function load(): Promise<void> {
    if (loading) return;
    loading = true;
    failure = null;
    try {
      access = await getAdminAccess(server.id);
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
    } finally {
      loading = false;
    }
  }

  async function rotate(): Promise<void> {
    if (rotating) return;
    rotating = true;
    failure = null;
    try {
      await rotateAdminPassword(server.id);
      access = await getAdminAccess(server.id);
      toasts.success(t('Admin password changed'), t('Update every tool that used the old one.'));
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
    } finally {
      rotating = false;
      confirmRotate = false;
    }
  }

  async function copy(what: 'password' | 'env', text: string): Promise<void> {
    if (!(await copyText(text))) {
      toasts.error(t('Could not copy'), t('Reveal the value and copy it by hand.'));
      return;
    }
    copied = what;
    clearTimeout(copiedTimer);
    copiedTimer = setTimeout(() => (copied = null), 1_500);
  }
</script>

<Card
  title={t('Admin port for external tools')}
  description={t('Lets a metrics exporter or a bot connect to the admin port of this server')}
>
  <div class="space-y-4 p-4 sm:p-5">
    <div class="flex items-start justify-between gap-4">
      <div class="min-w-0 text-sm">
        <p id="{id}-toggle" class="font-medium text-fg">{t('Share the admin port')}</p>
        <p id="{id}-toggle-help" class="text-xs text-subtle">
          {t(
            'Shows the admin port and its password to signed-in users. Whoever has them controls the game completely: console, saves, kicks and bans.',
          )}
        </p>
      </div>
      <Switch
        labelledby="{id}-toggle"
        describedby="{id}-toggle-help"
        checked={server.adminAccess}
        disabled={saving}
        onchange={toggle}
      />
    </div>

    {#if server.adminAccess}
      <dl class="sunken grid gap-x-4 gap-y-3 rounded-lg p-3 text-sm sm:grid-cols-[auto_1fr]">
        <dt class="label text-subtle sm:pt-1">{t('Admin port')}</dt>
        <dd class="min-w-0">
          <code class="font-mono text-fg">{server.adminPort ?? '—'}</code>
          <span class="text-xs text-subtle">/ TCP</span>
          <p class="mt-1 text-xs text-subtle">
            {t(
              'This is the port inside the container. Publish it in your Docker setup, or put the tool on the same Docker network, before connecting from elsewhere.',
            )}
          </p>
        </dd>

        <dt class="label text-subtle sm:pt-1">{t('Password')}</dt>
        <dd class="min-w-0">
          {#if access}
            <div class="flex flex-wrap items-center gap-2">
              <code class="min-w-0 flex-1 overflow-x-auto font-mono text-xs whitespace-nowrap text-fg">
                {revealed ? access.password : MASK}
              </code>
              <button
                type="button"
                class="btn btn-secondary !px-2 !py-1 text-xs"
                aria-pressed={revealed}
                onclick={() => (revealed = !revealed)}
              >
                {#if revealed}
                  <EyeOff class="size-3.5" />
                  {t('Hide')}
                {:else}
                  <Eye class="size-3.5" />
                  {t('Reveal')}
                {/if}
              </button>
              <button
                type="button"
                class="btn btn-secondary !px-2 !py-1 text-xs"
                onclick={() => access && copy('password', access.password)}
              >
                {#if copied === 'password'}
                  <Check class="size-3.5 text-ok-fg" />
                {:else}
                  <Copy class="size-3.5" />
                {/if}
                {t('Copy')}
              </button>
            </div>
          {:else}
            <button type="button" class="btn btn-secondary !px-2 !py-1 text-xs" disabled={loading} onclick={load}>
              {#if loading}
                <LoaderCircle class="size-3.5 animate-spin motion-reduce:animate-none" />
              {:else}
                <KeyRound class="size-3.5" />
              {/if}
              {t('Show the credentials')}
            </button>
          {/if}
        </dd>
      </dl>

      {#if access}
        <div class="space-y-2">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <p class="text-sm font-medium text-fg">{t('Environment for openttd-metrics')}</p>
            <button type="button" class="btn btn-secondary !px-2 !py-1 text-xs" onclick={() => copy('env', env)}>
              {#if copied === 'env'}
                <Check class="size-3.5 text-ok-fg" />
              {:else}
                <Copy class="size-3.5" />
              {/if}
              {t('Copy')}
            </button>
          </div>
          <pre
            class="overflow-x-auto rounded-lg border border-line-strong bg-canvas p-3 font-mono text-xs text-fg">{shownEnv}</pre>
          <p class="text-xs text-subtle">
            {#each rich(t('For <link>openttd-metrics</link>, which sends the statistics of the game to InfluxDB and Grafana. <code>OTTD_HOST</code> has to be an address the tool reaches this container at; <code>OTTD_SAVE_DIR</code> is only read if the data directory is mounted into the tool too.')) as part, index (index)}
              {#if part.slot === 'link'}
                <a class="underline underline-offset-2" href={METRICS_URL} target="_blank" rel="noopener">{part.text}</a>
              {:else if part.slot === 'code'}
                <code class="font-mono">{part.text}</code>
              {:else}
                {part.text}
              {/if}
            {/each}
          </p>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-3 border-t border-line pt-3">
          <p class="min-w-0 flex-1 text-xs text-subtle">
            {#if active}
              {t('Stop the server to change the password: OpenTTD only reads it when it starts.')}
            {:else}
              {t('A new password locks out every tool that has the current one.')}
            {/if}
          </p>
          <button
            type="button"
            class="btn btn-secondary"
            disabled={active || rotating}
            onclick={() => (confirmRotate = true)}
          >
            <RefreshCw class="size-4" />
            {t('Change the password')}
          </button>
        </div>
      {/if}
    {:else}
      <p class="text-xs text-subtle">
        {t(
          'While this is off, the password of the admin port stays with the manager. Switching it off later does not take the password back from tools that already have it: change the password for that.',
        )}
      </p>
    {/if}

    {#if failure}
      <Alert title={t('Admin port access failed')}>{failure}</Alert>
    {/if}
  </div>
</Card>

{#if confirmRotate}
  <ConfirmModal
    title={t('Change the admin password?')}
    confirmLabel={t('Change the password')}
    busy={rotating}
    onconfirm={rotate}
    oncancel={() => (confirmRotate = false)}
  >
    <p>
      {t(
        'The manager makes a new random password. Every tool that connects with the current one stops working until it is given the new one.',
      )}
    </p>
  </ConfirmModal>
{/if}
