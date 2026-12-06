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
import type { IconComponent } from './icons';

export interface ActivityView {
  label: string;
  icon: IconComponent;
  classes: string;
}

const EMERALD = 'tone-ok';
const ROSE = 'tone-danger';
const AMBER = 'tone-warn';
const SKY = 'tone-info';
const VIOLET = 'tone-special';
const ZINC = 'border-line-strong bg-raised/60 text-muted';

const VIEWS: Record<string, [IconComponent, string]> = {
  'server.created': [Plus, EMERALD],
  'server.deleted': [Trash2, ROSE],
  'server.started': [Play, EMERALD],
  'server.stopped': [Square, ZINC],
  'server.restarted': [RotateCw, SKY],
  'server.crashed': [TriangleAlert, ROSE],
  'server.paused': [Pause, AMBER],
  'server.unpaused': [Play, EMERALD],
  'config.updated': [SlidersHorizontal, AMBER],
  'save.created': [Save, VIOLET],
  'save.uploaded': [Upload, VIOLET],
  'save.loaded': [FolderOpen, VIOLET],
  'save.deleted': [Trash2, ROSE],
  'backup.created': [Archive, VIOLET],
  'backup.deleted': [Trash2, ROSE],
  'backup.restored': [ArchiveRestore, AMBER],
  'version.installed': [Download, EMERALD],
  'version.deleted': [Trash2, ROSE],
  'newgrf.uploaded': [Blocks, SKY],
  'newgrf.deleted': [Trash2, ROSE],
  'player.joined': [LogIn, EMERALD],
  'player.left': [LogOut, ZINC],
  'player.kicked': [UserX, AMBER],
  'player.banned': [Ban, ROSE],
  'player.unbanned': [ShieldCheck, EMERALD],
  'player.moved': [ArrowRightLeft, SKY],
  'company.founded': [Building2, EMERALD],
  'company.removed': [Building2, ROSE],
  'company.reset': [Eraser, AMBER],
};

export function activityView(action: string): ActivityView {
  const [icon, classes] = VIEWS[action] ?? [ActivityIcon, ZINC];
  const label = capitalize(action.replaceAll('.', ' '))
    .replace(/newgrf/i, 'NewGRF')
    .replace(/^Version /, 'OpenTTD version ');
  return { label, icon, classes };
}
