<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import { onMount } from 'svelte';
  import Alert from './components/Alert.svelte';
  import AppShell from './components/AppShell.svelte';
  import BrandMark from './components/BrandMark.svelte';
  import ConfirmModal from './components/ConfirmModal.svelte';
  import ToastContainer from './components/ToastContainer.svelte';
  import { auth } from './lib/auth.svelte';
  import { i18n, t } from './lib/i18n.svelte';
  import { router } from './lib/router.svelte';
  import { servers } from './lib/servers.svelte';
  import { system } from './lib/system.svelte';
  import { toasts } from './lib/toasts.svelte';
  import { ws } from './lib/ws.svelte';
  import Login from './pages/Login.svelte';
  import PublicStatus from './pages/PublicStatus.svelte';
  import Setup from './pages/Setup.svelte';

  // The public status page needs no session: it neither waits for the auth
  // check nor opens the live connection. Its title is its own.
  const publicRoute = $derived(router.route.name === 'public-status' ? router.route : null);
  let publicTitle = $state<string | null>(null);

  const title = $derived.by(() => {
    if (publicRoute) return publicTitle ?? t(publicRoute.title);
    switch (auth.phase) {
      case 'loading':
        return t('Loading');
      case 'setup':
        return t('Setup');
      case 'unauthenticated':
        return t('Sign in');
      case 'authenticated': {
        const { route } = router;
        // Route titles are kept in English and translated here, where they are shown.
        if (route.name !== 'server-detail') return t(route.title);
        return servers.byId(route.params.id)?.name ?? t(route.title);
      }
    }
  });

  // A failing reconnection may really be an expired session.
  $effect(() => {
    if (auth.phase === 'authenticated' && ws.reconnectAttempt > 0) void auth.verify();
  });

  // Asks where the session stands, once, as soon as a page needs it. That opens
  // the live connection only if a session turns out to be valid.
  let sessionChecked = false;
  $effect(() => {
    if (publicRoute || sessionChecked) return;
    sessionChecked = true;
    void auth.check();
  });

  onMount(() => {
    const cleanups = [
      router.start(),
      system.watch(),
      servers.watch(),
      auth.watch(),
      ws.on('error', ({ data }) => {
        const message =
          typeof data === 'object' && data !== null && 'message' in data
            ? String(data.message)
            : undefined;
        toasts.error(t('Server error'), message);
      }),
    ];
    return () => {
      ws.disconnect();
      for (const cleanup of cleanups) cleanup();
    };
  });
</script>

<svelte:head>
  <title>{title} · OpenTTD Server Manager</title>
</svelte:head>

<!-- Here rather than in the application frame: the setup page has something to lose too. -->
<svelte:window
  onbeforeunload={(event) => {
    if (router.dirty) event.preventDefault();
  }}
/>

<!-- A change of language rebuilds the page, so that every text follows it. -->
{#key i18n.current}
  {#if publicRoute}
    <PublicStatus id={publicRoute.params.id} ontitle={(next) => (publicTitle = next)} />
  {:else if auth.phase === 'authenticated'}
    <AppShell {title} />
  {:else if auth.phase === 'setup'}
    <Setup />
  {:else if auth.phase === 'unauthenticated'}
    <Login />
  {:else}
    <main class="flex min-h-screen flex-col items-center justify-center gap-4 p-4 text-center">
      <BrandMark class="size-12" />
      {#if auth.error}
        <div class="w-full max-w-sm space-y-3">
          <Alert title={t('Could not reach the manager')}>{auth.error.message}</Alert>
          <button type="button" class="btn btn-secondary" disabled={auth.checking} onclick={() => auth.check()}>
            <RefreshCw class="size-4 {auth.checking ? 'animate-spin' : ''}" />
            {t('Retry')}
          </button>
        </div>
      {:else}
        <p class="flex items-center gap-2 text-sm text-muted" role="status">
          <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
          {t('Connecting to the manager…')}
        </p>
      {/if}
    </main>
  {/if}
{/key}

{#if router.leaving}
  <ConfirmModal
    title={t('Leave without saving?')}
    confirmLabel={t('Discard and leave')}
    onconfirm={() => router.confirmLeave()}
    oncancel={() => router.cancelLeave()}
  >
    <p>{t('What is on this page is not saved and will be lost.')}</p>
  </ConfirmModal>
{/if}

<ToastContainer />
