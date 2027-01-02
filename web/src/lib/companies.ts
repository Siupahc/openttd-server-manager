/** Reading and naming the companies of a running game. */
import type { Company, EconomySnapshot, VehicleCounts } from './api';
import { msg, t } from './i18n.svelte';

export const SPECTATOR_ID = 255;
export const JOINING_ID = 254;

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

export function isCompany(value: unknown): value is Company {
  return (
    isRecord(value) &&
    typeof value.id === 'number' &&
    typeof value.name === 'string' &&
    typeof value.colour === 'number' &&
    typeof value.money === 'number' &&
    isRecord(value.vehicles) &&
    isRecord(value.stations)
  );
}

export function isEconomySnapshot(value: unknown): value is EconomySnapshot {
  return (
    isRecord(value) &&
    typeof value.id === 'number' &&
    typeof value.gameDate === 'string' &&
    typeof value.recordedAt === 'string' &&
    Array.isArray(value.companies) &&
    value.companies.every(
      (point) =>
        isRecord(point) &&
        typeof point.lifeId === 'number' &&
        typeof point.companyId === 'number' &&
        typeof point.value === 'number' &&
        isRecord(point.vehicles) &&
        isRecord(point.stations),
    )
  );
}

/** `#3`, as players count companies from one. */
export function companyNumber(id: number): string {
  return `#${id + 1}`;
}

export function companyName(company: { name: string }, id: number): string {
  return company.name || t('Company {number}', { number: companyNumber(id) });
}

export interface Affiliation {
  label: string;
  /** Palette index, or `null` when the player is in no known company. */
  colour: number | null;
}

/** Where a player is: a company, the spectators, or still joining. */
export function affiliation(
  companyId: number,
  companies: readonly Pick<Company, 'id' | 'name' | 'colour'>[],
): Affiliation {
  if (companyId === SPECTATOR_ID) return { label: t('Spectator'), colour: null };
  if (companyId === JOINING_ID) return { label: t('Joining'), colour: null };
  const company = companies.find((candidate) => candidate.id === companyId);
  if (company) return { label: companyName(company, companyId), colour: company.colour };
  const known = companyId >= 0 && companyId <= 14;
  return {
    label: known ? t('Company {number}', { number: companyNumber(companyId) }) : t('Unknown'),
    colour: null,
  };
}

/** The labels are marked for translation: pass them to `t()` where they are shown. */
export const VEHICLE_KINDS: readonly { key: keyof VehicleCounts; label: string; station: string }[] = [
  { key: 'trains', label: msg('Trains'), station: msg('Rail stations') },
  { key: 'trucks', label: msg('Trucks'), station: msg('Truck stops') },
  { key: 'buses', label: msg('Buses'), station: msg('Bus stops') },
  { key: 'planes', label: msg('Planes'), station: msg('Airports') },
  { key: 'ships', label: msg('Ships'), station: msg('Docks') },
];

export function totalCount(counts: VehicleCounts): number {
  return VEHICLE_KINDS.reduce((total, kind) => total + (counts[kind.key] ?? 0), 0);
}
