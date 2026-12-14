import { render, screen } from '@testing-library/react-native';

import { MatchupList } from './MatchupList';
import { teamRecords } from '@/lib/matchup';
import * as data from '@/mocks/data';

jest.mock('expo-router', () => ({
  ...jest.requireActual('expo-router'),
  useRouter: () => ({ push: jest.fn(), replace: jest.fn(), navigate: jest.fn() }),
}));

const draw = (gw: number) =>
  render(
    <MatchupList
      leagueId={data.LEAGUE_ID}
      matchups={data.matchupSummaries(gw)}
      records={teamRecords(data.standings())}
    />,
  );

describe('MatchupList', () => {
  it('shows how many starters each team has yet to play while live', async () => {
    const live = data.matchupSummaries(data.CURRENT_GW);
    expect(live[0].state).toBe('live');
    await draw(data.CURRENT_GW);
    const home = live[0].home as { yetToPlay?: number };
    expect(home.yetToPlay).toEqual(expect.any(Number));
    expect(screen.getAllByTestId('matchup-to-play-left')[0]).toHaveTextContent(
      `yet to play (${home.yetToPlay})`,
    );
  });

  it('leaves it out once the gameweek is over', async () => {
    await draw(data.CURRENT_GW - 1);
    expect(screen.queryByTestId('matchup-to-play-left')).toBeNull();
    expect(screen.queryByTestId('matchup-to-play-right')).toBeNull();
  });
});
