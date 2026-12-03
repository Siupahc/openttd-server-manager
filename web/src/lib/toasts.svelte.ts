import { untrack } from 'svelte';

export type ToastKind = 'success' | 'error' | 'warning' | 'info';

export interface Toast {
  id: number;
  kind: ToastKind;
  title: string;
  message?: string;
}

const MAX_TOASTS = 4;
const DURATION_MS: Record<ToastKind, number> = {
  success: 4_000,
  info: 4_000,
  warning: 6_000,
  error: 8_000,
};

class ToastStore {
  #items = $state.raw<readonly Toast[]>([]);
  readonly #timers = new Map<number, ReturnType<typeof setTimeout>>();
  #nextId = 1;

  get items(): readonly Toast[] {
    return this.#items;
  }

  push(kind: ToastKind, title: string, message?: string): number {
    return untrack(() => {
      const id = this.#nextId++;
      const next = [...this.#items, { id, kind, title, message }];
      for (const evicted of next.splice(0, next.length - MAX_TOASTS)) this.#clearTimer(evicted.id);
      this.#items = next;
      this.#timers.set(
        id,
        setTimeout(() => this.dismiss(id), DURATION_MS[kind]),
      );
      return id;
    });
  }

  success(title: string, message?: string): number {
    return this.push('success', title, message);
  }

  error(title: string, message?: string): number {
    return this.push('error', title, message);
  }

  warning(title: string, message?: string): number {
    return this.push('warning', title, message);
  }

  info(title: string, message?: string): number {
    return this.push('info', title, message);
  }

  dismiss(id: number): void {
    untrack(() => {
      this.#clearTimer(id);
      this.#items = this.#items.filter((toast) => toast.id !== id);
    });
  }

  #clearTimer(id: number): void {
    clearTimeout(this.#timers.get(id));
    this.#timers.delete(id);
  }
}

export const toasts = new ToastStore();
