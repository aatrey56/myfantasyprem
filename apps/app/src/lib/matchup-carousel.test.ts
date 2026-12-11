import { accuracyLabel, averageLabel, carouselOrder } from './matchup-carousel';

const team = (id: string) =>
  ({ kind: 'team', team: { id, name: id, managerName: id } }) as unknown as {
    kind: 'team';
    team: { id: string; name: string; managerName: string };
  };
const m = (id: string, home: string, away: string) => ({ id, home: team(home), away: team(away) });
const list = [m('a', 't1', 't2'), m('b', 't3', 't4'), m('c', 't5', 't6')];

describe('carouselOrder', () => {
  it('puts my matchup first and keeps the rest in order', () => {
    expect(carouselOrder(list, 't6').map((x) => x.id)).toEqual(['c', 'a', 'b']);
    expect(carouselOrder(list, 't3').map((x) => x.id)).toEqual(['b', 'a', 'c']);
  });
  it('keeps the server order when I am not in the gameweek', () => {
    expect(carouselOrder(list, undefined).map((x) => x.id)).toEqual(['a', 'b', 'c']);
    expect(carouselOrder(list, 'tx').map((x) => x.id)).toEqual(['a', 'b', 'c']);
  });
});

describe('labels', () => {
  it('formats accuracy and averages, a dash without one', () => {
    expect(accuracyLabel(0.876)).toBe('88%');
    expect(accuracyLabel(null)).toBe('–');
    expect(averageLabel(53.3)).toBe('53.3');
    expect(averageLabel(undefined)).toBe('–');
  });
});
