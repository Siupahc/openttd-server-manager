/** The Czech dictionary: English source text to Czech, one file per area of the UI. */
import type { Messages } from '../../lib/i18n.svelte';
import content from './content';
import core from './core';
import serverCreate from './server-create';
import serverLive from './server-live';
import settingsStats from './settings-stats';
import shell from './shell';
import systemAuth from './system-auth';

/** The parts, by name, so that the tests can tell where a text comes from. */
export const parts: Readonly<Record<string, Messages>> = {
  core,
  shell,
  'system-auth': systemAuth,
  'server-create': serverCreate,
  'server-live': serverLive,
  'settings-stats': settingsStats,
  content,
};

const messages: Messages = Object.assign({}, ...Object.values(parts));

export default messages;
