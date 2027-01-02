/** Icon and colour of each kind of activity. */
import ActivityIcon from '@lucide/svelte/icons/activity';
import Archive from '@lucide/svelte/icons/archive';
import ArchiveRestore from '@lucide/svelte/icons/archive-restore';
import ArrowRightLeft from '@lucide/svelte/icons/arrow-right-left';
import Ban from '@lucide/svelte/icons/ban';
import Blocks from '@lucide/svelte/icons/blocks';
import Building2 from '@lucide/svelte/icons/building-2';
import Download from '@lucide/svelte/icons/download';
import Eraser from '@lucide/svelte/icons/eraser';
import FolderOpen from '@lucide/svelte/icons/folder-open';
import LogIn from '@lucide/svelte/icons/log-in';
import LogOut from '@lucide/svelte/icons/log-out';
import Pause from '@lucide/svelte/icons/pause';
import Play from '@lucide/svelte/icons/play';
import Plus from '@lucide/svelte/icons/plus';
import RotateCw from '@lucide/svelte/icons/rotate-cw';
import Save from '@lucide/svelte/icons/save';
import ShieldCheck from '@lucide/svelte/icons/shield-check';
import SlidersHorizontal from '@lucide/svelte/icons/sliders-horizontal';
import Square from '@lucide/svelte/icons/square';
import Trash2 from '@lucide/svelte/icons/trash-2';
import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
import Upload from '@lucide/svelte/icons/upload';
import UserX from '@lucide/svelte/icons/user-x';
import { capitalize } from './format';
import { msg, t } from './i18n.svelte';
import type { IconComponent } from './icons';

export interface ActivityView {
  label: string;
  icon: IconComponent;
  classes: string;
}

const EMERALD = 'text-ok-fg';
const ROSE = 'text-danger-fg';
const AMBER = 'text-warn-fg';
const SKY = 'text-info-fg';
const VIOLET = 'text-special-fg';
const ZINC = 'text-muted';

/** Icon, colour and label of each action. The labels are translated in {@link activityView}. */
const VIEWS: Record<string, [icon: IconComponent, classes: string, label: string]> = {
  'server.created': [Plus, EMERALD, msg('Server created')],
  'server.deleted': [Trash2, ROSE, msg('Server deleted')],
  'server.started': [Play, EMERALD, msg('Server started')],
  'server.stopped': [Square, ZINC, msg('Server stopped')],
  'server.restarted': [RotateCw, SKY, msg('Server restarted')],
  'server.crashed': [TriangleAlert, ROSE, msg('Server crashed')],
  'server.paused': [Pause, AMBER, msg('Server paused')],
  'server.unpaused': [Play, EMERALD, msg('Server unpaused')],
  'config.updated': [SlidersHorizontal, AMBER, msg('Config updated')],
  'save.created': [Save, VIOLET, msg('Save created')],
  'save.uploaded': [Upload, VIOLET, msg('Save uploaded')],
  'save.loaded': [FolderOpen, VIOLET, msg('Save loaded')],
  'save.deleted': [Trash2, ROSE, msg('Save deleted')],
  'backup.created': [Archive, VIOLET, msg('Backup created')],
  'backup.deleted': [Trash2, ROSE, msg('Backup deleted')],
  'backup.restored': [ArchiveRestore, AMBER, msg('Backup restored')],
  'version.installed': [Download, EMERALD, msg('OpenTTD version installed')],
  'version.deleted': [Trash2, ROSE, msg('OpenTTD version deleted')],
  'newgrf.uploaded': [Blocks, SKY, msg('NewGRF uploaded')],
  'newgrf.deleted': [Trash2, ROSE, msg('NewGRF deleted')],
  'player.joined': [LogIn, EMERALD, msg('Player joined')],
  'player.left': [LogOut, ZINC, msg('Player left')],
  'player.kicked': [UserX, AMBER, msg('Player kicked')],
  'player.banned': [Ban, ROSE, msg('Player banned')],
  'player.unbanned': [ShieldCheck, EMERALD, msg('Player unbanned')],
  'player.moved': [ArrowRightLeft, SKY, msg('Player moved')],
  'company.founded': [Building2, EMERALD, msg('Company founded')],
  'company.removed': [Building2, ROSE, msg('Company removed')],
  'company.reset': [Eraser, AMBER, msg('Company reset')],
};

/** The name of an action this version does not know, read off its id. */
function genericLabel(action: string): string {
  return capitalize(action.replaceAll('.', ' '))
    .replace(/newgrf/i, 'NewGRF')
    .replace(/^Version /, 'OpenTTD version ');
}

/** How an action is shown; its `label` is translated. */
export function activityView(action: string): ActivityView {
  const known = Object.hasOwn(VIEWS, action) ? VIEWS[action] : undefined;
  if (!known) return { label: genericLabel(action), icon: ActivityIcon, classes: ZINC };
  const [icon, classes, label] = known;
  return { label: t(label), icon, classes };
}
