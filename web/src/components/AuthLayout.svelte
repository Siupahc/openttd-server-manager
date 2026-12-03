<script lang="ts">
  import type { Snippet } from 'svelte';
  import BrandMark from './BrandMark.svelte';

  interface Props {
    title: string;
    description: string;
    children: Snippet;
  }

  let { title, description, children }: Props = $props();
</script>

<main class="flex min-h-screen items-center justify-center p-4">
  <div class="w-full max-w-sm">
    <div class="mb-6 flex flex-col items-center text-center">
      <BrandMark class="size-12" />
      <p class="mt-3 text-xs font-medium tracking-wider text-zinc-500 uppercase">
        OpenTTD Server Manager
      </p>
      <h1 class="mt-1 text-xl font-semibold text-zinc-50">{title}</h1>
      <p class="mt-1 text-sm text-zinc-400">{description}</p>
    </div>
    <div class="rounded-2xl border border-zinc-800 bg-zinc-900/60 p-5 shadow-xl shadow-black/30">
      {@render children()}
    </div>
  </div>
</main>
