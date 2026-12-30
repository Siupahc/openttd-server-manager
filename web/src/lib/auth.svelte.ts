/**
 * Session state of the SPA. Live data (WebSocket, stores) only exists while
 * authenticated: it is opened on the way in and torn down on the way out.
 */
import { untrack } from 'svelte';
import {
  ApiError,
  getAuthStatus,
  getMe,
  login,
  logout,
  onUnauthorized,
  setupAdmin,
  updateProfile,
  type Credentials,
  type SetupCredentials,
  type User,
} from './api';
import { clearCommandHistory } from './console.svelte';
import { i18n, isLocale, t, type Locale } from './i18n.svelte';
import { lifecycle } from './lifecycle.svelte';
import { servers } from './servers.svelte';
import { system } from './system.svelte';
import { toasts } from './toasts.svelte';
import { ws } from './ws.svelte';

export type AuthPhase = 'loading' | 'setup' | 'unauthenticated' | 'authenticated';

class AuthStore {
  #phase = $state<AuthPhase>('loading');
  #setupTokenRequired = $state(false);
  #user = $state.raw<User | null>(null);
  #error = $state.raw<ApiError | null>(null);
  #notice = $state<string | null>(null);
  #checking = $state(false);
  #signingOut = $state(false);
  #verifying = false;

  get phase(): AuthPhase {
    return this.#phase;
  }

  get setupTokenRequired(): boolean {
    return this.#setupTokenRequired;
  }

  get user(): User | null {
    return this.#user;
  }

  /** Why the session status could not be determined, while `loading`. */
  get error(): ApiError | null {
    return this.#error;
  }

  /** Explanation to show on the sign in page, such as an expired session. */
  get notice(): string | null {
    return this.#notice;
  }

  get checking(): boolean {
    return this.#checking;
  }

  get signingOut(): boolean {
    return this.#signingOut;
  }

  /** Reacts to rejected requests. Returns a cleanup function. */
  watch(): () => void {
    return onUnauthorized(() => this.expire());
  }

  /** Asks the manager where the session stands. */
  async check(): Promise<void> {
    if (untrack(() => this.#checking)) return;
    this.#checking = true;
    try {
      const status = await getAuthStatus();
      this.#error = null;
      this.#setupTokenRequired = Boolean(status.setupTokenRequired);
      if (status.authenticated && status.user) this.#enter(status.user);
      else this.#phase = status.needsSetup ? 'setup' : 'unauthenticated';
    } catch (error) {
      this.#error =
        error instanceof ApiError ? error : new ApiError('UNKNOWN', String(error), 0, { cause: error });
    } finally {
      this.#checking = false;
    }
  }

  /**
   * Creates the first administrator and opens a session. The setup page stays
   * until {@link finishSetup}. Throws {@link ApiError}.
   */
  async setup(credentials: SetupCredentials): Promise<void> {
    try {
      const { user } = await setupAdmin(credentials);
      this.#setupTokenRequired = false;
      this.#user = user;
    } catch (error) {
      // Someone else completed the setup in the meantime.
      if (error instanceof ApiError && error.status === 409) {
        this.#notice = t('An administrator account already exists. Sign in instead.');
        this.#phase = 'unauthenticated';
      }
      throw error;
    }
  }

  /** Enters the application after {@link setup}. */
  finishSetup(): void {
    const user = untrack(() => this.#user);
    if (user) this.#enter(user);
  }

  /** Records whether the account now has two-factor authentication. */
  setTwoFactor(enabled: boolean): void {
    untrack(() => {
      if (this.#user && this.#user.twoFactorEnabled !== enabled) {
        this.#user = { ...this.#user, twoFactorEnabled: enabled };
      }
    });
  }

  /**
   * Switches the language of the UI and keeps it with the account, so that it
   * follows the user to other browsers. Before signing in, it is only kept in
   * this browser. Throws {@link ApiError} if the account could not be updated;
   * the UI has switched nonetheless.
   */
  async setLanguage(locale: Locale): Promise<void> {
    i18n.set(locale);
    const user = untrack(() => this.#user);
    if (!user || user.language === locale) return;
    const { user: updated } = await updateProfile({ language: locale });
    untrack(() => {
      if (this.#user?.id === updated.id) this.#user = updated;
    });
  }

  /** Throws {@link ApiError}. */
  async login(credentials: Credentials): Promise<void> {
    const { user } = await login(credentials);
    this.#enter(user);
  }

  /** Leaves the authenticated UI at once, then revokes the session. */
  async logout(): Promise<void> {
    if (untrack(() => this.#signingOut)) return;
    this.#signingOut = true;
    this.#leave(null);
    try {
      await logout();
    } catch (error) {
      if (!(error instanceof ApiError && error.status === 401)) {
        toasts.warning(
          t('Sign out not confirmed'),
          t('The manager could not be reached, so the session may still be active.'),
        );
      }
    } finally {
      this.#signingOut = false;
    }
  }

  /** Drops a session the manager no longer accepts. */
  expire(): void {
    untrack(() => {
      // During the setup, there is a session once the account exists.
      const signedIn = this.#phase === 'authenticated' || (this.#phase === 'setup' && this.#user !== null);
      if (signedIn) this.#leave(t('Your session has expired. Sign in again.'));
    });
  }

  /**
   * Checks the session once. A browser hides why a WebSocket upgrade failed, so
   * this tells an expired session apart from an unreachable manager.
   */
  async verify(): Promise<void> {
    if (this.#verifying || untrack(() => this.#phase) !== 'authenticated') return;
    this.#verifying = true;
    try {
      await getMe();
    } catch {
      // A 401 is handled by the hook; other failures say nothing about the session.
    } finally {
      this.#verifying = false;
    }
  }

  #enter(user: User): void {
    untrack(() => {
      this.#reset();
      this.#user = user;
      this.#notice = null;
      this.#phase = 'authenticated';
      this.#adoptLanguage(user);
      ws.connect();
      system.load();
    });
  }

  #leave(notice: string | null): void {
    ws.disconnect();
    this.#reset();
    this.#user = null;
    this.#notice = notice;
    this.#phase = 'unauthenticated';
  }

  /**
   * The language kept with the account wins over the one of this browser. An
   * account that has none keeps following the browser.
   */
  #adoptLanguage(user: User): void {
    if (isLocale(user.language) && user.language !== i18n.current) i18n.set(user.language);
  }

  /** Discards everything belonging to a session. */
  #reset(): void {
    servers.clear();
    system.reset();
    lifecycle.clear();
    clearCommandHistory();
    ws.clearEvents();
  }
}

export const auth = new AuthStore();
