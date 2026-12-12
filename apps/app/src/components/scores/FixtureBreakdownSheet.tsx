import type { Schemas } from '@myfantasyprem/api-client';
import { View } from 'react-native';

import { AppText } from '../AppText';
import { ClubTag, PositionBadge } from '../Badges';
import { BreakdownLines } from '../matchup/PointsBreakdownSheet';
import { Sheet } from '../Sheet';
import { fixturePhase, scoreText } from '@/lib/scores';
import { useTheme } from '@/theme';

interface Props {
  player: Schemas['FixturePlayer'] | null;
  fixture: Schemas['GameweekFixture'];
  onClose: () => void;
}

/**
 * A box-score player's points in this one fixture, line by line (the
 * matchup breakdown's lines): a small centred pop-up from the points.
 */
export function FixtureBreakdownSheet({ player, fixture, onClose }: Props) {
  return (
    <Sheet
      visible={player !== null}
      onClose={onClose}
      title={player ? player.player.displayName : 'Points'}
      testID="fixture-breakdown"
      presentation="center"
      wideWidth={420}
    >
      {player ? <Breakdown p={player} fixture={fixture} /> : null}
    </Sheet>
  );
}

function Breakdown({
  p,
  fixture: f,
}: {
  p: Schemas['FixturePlayer'];
  fixture: Schemas['GameweekFixture'];
}) {
  const { colors, spacing, radii } = useTheme();
  const phase = fixturePhase(f.status);
  const started = phase === 'live' || phase === 'done';
  const match = `${f.home.code} v ${f.away.code}${
    started ? ` · ${scoreText(f.homeScore)}-${scoreText(f.awayScore)}` : ''
  }`;
  return (
    <View style={{ gap: spacing.lg }}>
      <View style={{ flexDirection: 'row', alignItems: 'center', gap: spacing.md }}>
        <PositionBadge position={p.player.position} />
        <View style={{ flex: 1, minWidth: 0, gap: 2 }}>
          <ClubTag code={p.player.club.code} name={p.player.club.name} />
          <AppText variant="meta" muted numberOfLines={1} testID="fixture-breakdown-match">
            {match}
          </AppText>
        </View>
        <View style={{ alignItems: 'flex-end' }}>
          <AppText variant="display" numeric testID="breakdown-total">
            {p.points}
          </AppText>
          <AppText variant="eyebrow" subtle>
            pts
          </AppText>
        </View>
      </View>
      <View
        style={{
          borderWidth: 1,
          borderColor: colors.border,
          borderRadius: radii.md,
          overflow: 'hidden',
        }}
      >
        {p.breakdown.length === 0 ? (
          <AppText variant="meta" muted style={{ padding: spacing.md }} testID="breakdown-blank">
            {phase === 'done' ? 'Did not play.' : 'Not played yet.'}
          </AppText>
        ) : (
          // The lines draw a divider above each: the first sits on the box's edge.
          <View style={{ marginTop: -1 }}>
            <BreakdownLines lines={p.breakdown} />
          </View>
        )}
      </View>
    </View>
  );
}
