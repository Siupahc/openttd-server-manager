import { describe, expect, it } from 'vitest';
import type { Company, CompanyEconomyPoint, EconomySnapshot } from './api';
import {
  affiliation,
  companyName,
  companyNumber,
  isCompany,
  isEconomySnapshot,
  JOINING_ID,
  SPECTATOR_ID,
  totalCount,
} from './companies';

const counts = { trains: 1, trucks: 2, buses: 3, planes: 4, ships: 5 };
const quarter = { companyValue: 0, performance: 0, deliveredCargo: 0 };

const company: Company = {
  id: 2,
  name: 'Acme Transport',
  managerName: 'Alex',
  colour: 7,
  inauguratedYear: 1950,
  isAI: false,
  quartersOfBankruptcy: 0,
  money: 100,
  loan: 0,
  income: 0,
  deliveredCargo: 0,
  companyValue: 0,
  performance: 0,
  history: [quarter, quarter],
  vehicles: counts,
  stations: counts,
  playerCount: 1,
};

const point: CompanyEconomyPoint = {
  lifeId: 1,
  companyId: 0,
  name: 'Acme',
  colour: 1,
  money: 0,
  loan: 0,
  income: 0,
  value: 10,
  performance: 0,
  cargo: 0,
  vehicles: counts,
  stations: counts,
};

const snapshot: EconomySnapshot = {
  id: 1,
  gameDate: '1950-01-01',
  recordedAt: '2026-01-01T00:00:00Z',
  companies: [point],
};

describe('affiliation', () => {
  it('names spectators and joining players', () => {
    expect(affiliation(SPECTATOR_ID, [company])).toEqual({ label: 'Spectator', colour: null });
    expect(affiliation(JOINING_ID, [company])).toEqual({ label: 'Joining', colour: null });
  });

  it('gives the name and colour of a known company', () => {
    expect(affiliation(2, [company])).toEqual({ label: 'Acme Transport', colour: 7 });
    expect(affiliation(2, [{ id: 2, name: '', colour: 0 }])).toEqual({
      label: 'Company #3',
      colour: 0,
    });
  });

  it('numbers a valid company that is not listed', () => {
    expect(affiliation(0, [])).toEqual({ label: 'Company #1', colour: null });
    expect(affiliation(14, [company])).toEqual({ label: 'Company #15', colour: null });
  });

  it.each([-1, 15, 100])('calls company %d unknown', (id) => {
    expect(affiliation(id, [company])).toEqual({ label: 'Unknown', colour: null });
  });
});

describe('company names and counts', () => {
  it('counts companies from one', () => {
    expect(companyNumber(0)).toBe('#1');
    expect(companyName({ name: 'Acme' }, 0)).toBe('Acme');
    expect(companyName({ name: '' }, 4)).toBe('Company #5');
  });

  it('totals all vehicle kinds', () => {
    expect(totalCount(counts)).toBe(15);
    expect(totalCount({ trains: 0, trucks: 0, buses: 0, planes: 0, ships: 0 })).toBe(0);
  });
});

describe('isCompany', () => {
  it('accepts a company', () => {
    expect(isCompany(company)).toBe(true);
  });

  it('rejects other values', () => {
    for (const value of [null, undefined, 'x', 3, [], {}]) expect(isCompany(value)).toBe(false);
  });

  it.each(['id', 'name', 'colour', 'money', 'vehicles', 'stations'])('requires %s', (key) => {
    expect(isCompany({ ...company, [key]: undefined })).toBe(false);
  });
});

describe('isEconomySnapshot', () => {
  it('accepts a snapshot, with or without companies', () => {
    expect(isEconomySnapshot(snapshot)).toBe(true);
    expect(isEconomySnapshot({ ...snapshot, companies: [] })).toBe(true);
  });

  it('rejects other values', () => {
    for (const value of [null, 'x', [], {}]) expect(isEconomySnapshot(value)).toBe(false);
  });

  it.each(['id', 'gameDate', 'recordedAt', 'companies'])('requires %s', (key) => {
    expect(isEconomySnapshot({ ...snapshot, [key]: undefined })).toBe(false);
  });

  it.each(['lifeId', 'companyId', 'value', 'vehicles', 'stations'])(
    'requires %s of every company',
    (key) => {
      const companies = [point, { ...point, [key]: undefined }];
      expect(isEconomySnapshot({ ...snapshot, companies })).toBe(false);
    },
  );
});
