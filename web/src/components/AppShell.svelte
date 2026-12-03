<script lang="ts">
  import { onMount } from 'svelte';
  import CreateServer from '../pages/CreateServer.svelte';
  import Dashboard from '../pages/Dashboard.svelte';
  import NewGRFs from '../pages/NewGRFs.svelte';
  import NotFound from '../pages/NotFound.svelte';
  import ServerDetail from '../pages/ServerDetail.svelte';
  import System from '../pages/System.svelte';
  import Webhooks from '../pages/Webhooks.svelte';
  import { router } from '../lib/router.svelte';
  import { system } from '../lib/system.svelte';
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

  // Close the mobile drawer on any navigation, including back/forward.
  $effect(() => {
    void router.path;
    drawerOpen = false;
  });
</script>

<svelte:window
  onkeydown={(event) => {
    if (event.key === 'Escape') drawerOpen = false;
  }}
/>

<Sidebar
  open={drawerOpen}
  {collapsed}
  onclose={() => (drawerOpen = false)}
  ontogglecollapse={toggleCollapsed}
/>

<div
  class="flex min-h-screen flex-col transition-[padding] duration-200 motion-reduce:transition-none {collapsed
    ? 'lg:pl-16'
    : 'lg:pl-64'}"
>
  <Topbar {title} menuOpen={drawerOpen} onmenu={() => (drawerOpen = true)} />
  <main class="mx-auto w-full max-w-7xl flex-1 p-4 sm:p-6">
    <UpdateBanner />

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
