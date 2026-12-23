import { describe, expect, it } from 'vitest';
import { formatParams, isNewGRFFilename, newGRFKey, parseParams } from './newgrfs';

const INVALID = { error: 'Use whole numbers from 0 to 4294967295, separated by commas.' };

describe('parseParams', () => {
  it('reads nothing from a blank text', () => {
    expect(parseParams('')).toEqual({ params: [] });
    expect(parseParams('  \n ')).toEqual({ params: [] });
  });

  it('accepts commas and blanks as separators', () => {
    for (const text of ['1,2,3', '1, 2 ,3', ' 1 2\t3 ', '1 2,\n3']) {
      expect(parseParams(text)).toEqual({ params: [1, 2, 3] });
    }
  });

  it('accepts the whole uint32 range', () => {
    expect(parseParams('0, 4294967295')).toEqual({ params: [0, 4_294_967_295] });
  });

  it.each(['4294967296', '-1', '1.5', '1e3', '0x10', 'a', '1,,2', '1,', ',1'])(
    'rejects %s',
    (text) => {
      expect(parseParams(text)).toEqual(INVALID);
    },
  );

  it('accepts at most 128 parameters', () => {
    expect(parseParams('7 '.repeat(128))).toEqual({ params: Array<number>(128).fill(7) });
    expect(parseParams('7 '.repeat(129))).toEqual({ error: 'Use at most 128 parameters.' });
  });
});

describe('formatParams', () => {
  it('joins parameters in a form parseParams reads back', () => {
    expect(formatParams([])).toBe('');
    expect(formatParams([1, 0, 42])).toBe('1, 0, 42');
    expect(parseParams(formatParams([1, 0, 42]))).toEqual({ params: [1, 0, 42] });
  });
});

describe('newGRFKey', () => {
  it('ignores the case of the hexadecimal parts', () => {
    expect(newGRFKey({ grfid: '4D474201', md5: 'ABCDEF' })).toBe('4d474201-abcdef');
  });
});

describe('isNewGRFFilename', () => {
  it('accepts .grf and .tar files', () => {
    for (const name of ['a.grf', 'B.GRF', 'pack.tar', 'x.y.Tar']) {
      expect(isNewGRFFilename(name)).toBe(true);
    }
  });

  it('rejects other names', () => {
    for (const name of ['grf', 'a.grf.zip', 'a.tar.gz', 'a.sav', '']) {
      expect(isNewGRFFilename(name)).toBe(false);
    }
  });
});
