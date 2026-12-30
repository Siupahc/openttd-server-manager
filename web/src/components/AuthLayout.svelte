<script lang="ts">
  import type { Snippet } from 'svelte';
  import BrandMark from './BrandMark.svelte';
  import LanguagePicker from './LanguagePicker.svelte';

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
      <p class="mt-3 label text-subtle">
        OpenTTD Server Manager
      </p>
      <h1 class="mt-1 text-xl title font-semibold text-fg-strong">{title}</h1>
      <p class="mt-1 text-sm text-muted">{description}</p>
    </div>
    <div class="surface p-5 signal:shadow-xl signal:shadow-black/30">
      {@render children()}
    </div>
    <div class="mt-4">
      <LanguagePicker compact />
    </div>
  </div>
</main>
