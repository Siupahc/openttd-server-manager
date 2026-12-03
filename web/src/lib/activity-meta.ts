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

const EMERALD = 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300';
const ROSE = 'border-rose-500/30 bg-rose-500/10 text-rose-300';
const AMBER = 'border-amber-500/30 bg-amber-500/10 text-amber-300';
const SKY = 'border-sky-500/30 bg-sky-500/10 text-sky-300';
const VIOLET = 'border-violet-500/30 bg-violet-500/10 text-violet-300';
const ZINC = 'border-zinc-700 bg-zinc-800/60 text-zinc-400';

const VIEWS: Record<string, [IconComponent, string]> = {
  'server.created': [Plus, EMERALD],
  'server.deleted': [Trash2, ROSE],
  'server.started': [Play, EMERALD],
  'server.stopped': [Square, ZINC],
  'server.restarted': [RotateCw, SKY],
  'server.crashed': [TriangleAlert, ROSE],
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
