/** Reading and naming the companies of a running game. */
import type { Company, EconomySnapshot, VehicleCounts } from './api';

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
  return company.name || `Company ${companyNumber(id)}`;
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
  if (companyId === SPECTATOR_ID) return { label: 'Spectator', colour: null };
  if (companyId === JOINING_ID) return { label: 'Joining', colour: null };
  const company = companies.find((candidate) => candidate.id === companyId);
  if (company) return { label: companyName(company, companyId), colour: company.colour };
  const known = companyId >= 0 && companyId <= 14;
  return { label: known ? `Company ${companyNumber(companyId)}` : 'Unknown', colour: null };
}

export const VEHICLE_KINDS: readonly { key: keyof VehicleCounts; label: string; station: string }[] = [
  { key: 'trains', label: 'Trains', station: 'Rail stations' },
  { key: 'trucks', label: 'Trucks', station: 'Truck stops' },
  { key: 'buses', label: 'Buses', station: 'Bus stops' },
  { key: 'planes', label: 'Planes', station: 'Airports' },
  { key: 'ships', label: 'Ships', station: 'Docks' },
];

export function totalCount(counts: VehicleCounts): number {
  return VEHICLE_KINDS.reduce((total, kind) => total + (counts[kind.key] ?? 0), 0);
}
