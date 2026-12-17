<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import CreateServer from '../pages/CreateServer.svelte';
  import Dashboard from '../pages/Dashboard.svelte';
  import NewGRFs from '../pages/NewGRFs.svelte';
  import NotFound from '../pages/NotFound.svelte';
  import ServerDetail from '../pages/ServerDetail.svelte';
  import System from '../pages/System.svelte';
  import Webhooks from '../pages/Webhooks.svelte';
  import { focusPageTitle } from '../lib/dialog';
  import { router } from '../lib/router.svelte';
  import { servers } from '../lib/servers.svelte';
  import { system } from '../lib/system.svelte';
  import Alert from './Alert.svelte';
  import ConfirmModal from './ConfirmModal.svelte';
  import Sidebar from './Sidebar.svelte';
  import Topbar from './Topbar.svelte';
  import UpdateBanner from './UpdateBanner.svelte';

  /** The frame of the signed in application. */
  let { title }: { title: string } = $props();

  const COLLAPSED_KEY = 'ottd.sidebar.collapsed';

  function readCollapsed(): boolean {
    try {
      return localStorage.getItem(COLLAPSED_KEY) === '1';
    } catch {
      return false;
    }
  }

  let drawerOpen = $state(false);
  /** The sidebar is always there on large screens, where it never is a drawer. */
  const large = new MediaQuery('min-width: 64rem');
  const drawer = $derived(drawerOpen && !large.current);
  let collapsed = $state(readCollapsed());

  function toggleCollapsed(): void {
    collapsed = !collapsed;
    try {
      localStorage.setItem(COLLAPSED_KEY, collapsed ? '1' : '0');
    } catch {
      // The preference is only a convenience; ignore unavailable storage.
    }
  }

  // The update status is wanted on every page.
  onMount(() => system.load());

  // Any navigation, including back/forward, closes the mobile drawer and moves
  // the focus to the new page instead of leaving it on a link that is gone.
  let shownPath = router.path;
  $effect(() => {
    const { path } = router;
    drawerOpen = false;
    if (path === shownPath) return;
    shownPath = path;
    // The page is inert until the drawer has closed.
    void tick().then(focusPageTitle);
  });

  /** Reconnections usually take a second: only a lasting loss is announced. */
  const LOST_AFTER_MS = 2_000;
  let lost = $state(false);
  $effect(() => {
    if (!servers.stale) return;
    const timer = setTimeout(() => (lost = true), LOST_AFTER_MS);
    return () => {
      clearTimeout(timer);
      lost = false;
    };
  });
</script>

<svelte:window
  onkeydown={(event) => {
    if (event.key === 'Escape') drawerOpen = false;
  }}
  onbeforeunload={(event) => {
    if (router.dirty) event.preventDefault();
  }}
/>

<Sidebar
  open={drawer}
  {collapsed}
  onclose={() => (drawerOpen = false)}
  ontogglecollapse={toggleCollapsed}
/>

<div
  inert={drawer}
  class="flex min-h-screen flex-col transition-[padding] duration-200 motion-reduce:transition-none {collapsed
    ? 'lg:pl-16'
    : 'lg:pl-64'}"
>
  <Topbar {title} menuOpen={drawer} onmenu={() => (drawerOpen = true)} />
  <main class="mx-auto w-full max-w-7xl flex-1 p-4 sm:p-6">
    <UpdateBanner />

    {#if lost}
      <div class="mb-4 sm:mb-6">
        <Alert tone="warn" title="Connection to the manager lost">
          Servers, players and logs are shown as last received. They update on their own once the manager answers again.
        </Alert>
      </div>
    {/if}

    {#if router.route.name === 'dashboard'}
      <Dashboard />
    {:else if router.route.name === 'server-create'}
      <CreateServer />
    {:else if router.route.name === 'server-detail'}
      {#key router.route.params.id}
        <ServerDetail id={router.route.params.id} />
      {/key}
    {:else if router.route.name === 'newgrfs'}
      <NewGRFs />
    {:else if router.route.name === 'webhooks'}
      <Webhooks />
    {:else if router.route.name === 'system'}
      <System />
    {:else}
      <NotFound />
    {/if}
  </main>
</div>

{#if router.leaving}
  <ConfirmModal
    title="Leave without saving?"
    confirmLabel="Discard and leave"
    onconfirm={() => router.confirmLeave()}
    oncancel={() => router.cancelLeave()}
  >
    <p>What you entered on this page is not saved and will be lost.</p>
  </ConfirmModal>
{/if}
