import { charCounter, cleanName, NAME_MAX, nameLength } from './names';

describe('cleanName', () => {
  it.each([
    ['  Jordan K.  ', 'Jordan K.'],
    ['Jordan -', 'Jordan'],
    ['Jordan K. - ', 'Jordan K.'],
    ['Mary-Jane', 'Mary-Jane'],
    ['Sam P.', 'Sam P.'],
    ['Al —, ', 'Al'],
    [' - ', ''],
    ['Zoë_', 'Zoë'],
    ['Smith / Jones /', 'Smith / Jones'],
  ])('%j saves as %j', (input, want) => {
    expect(cleanName(input)).toBe(want);
  });
});

describe('charCounter', () => {
  it('appears near the limit only', () => {
    expect(charCounter('a'.repeat(23), NAME_MAX)).toBeNull();
    expect(charCounter('a'.repeat(24), NAME_MAX)).toBe('24/32');
    expect(charCounter('a'.repeat(32), NAME_MAX)).toBe('32/32');
  });

  it('counts characters, not UTF-16 units', () => {
    expect(nameLength('⚽'.repeat(3))).toBe(3);
  });
});
