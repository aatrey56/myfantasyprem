import type { Schemas } from '@myfantasyprem/api-client';
import { View } from 'react-native';

import { AppText } from '../AppText';
import { Card } from '../Card';
import { FormSquares } from '../league/StandingsTable';
import { ResultChip } from './MatchupHero';
import { ToPlayRow } from './ScoreHeader';
import { sideName, teamOf, type AnySide } from '@/lib/matchup';
import {
  compareSeasons,
  meetingsOf,
  meetingsRecord,
  playedRow,
  type Better,
  type CompareRow,
  type TeamSeason,
} from '@/lib/matchup-compare';
import { tint, useTheme } from '@/theme';

type Side = AnySide | Schemas['MatchupDetailSide'];

interface Props {
  /** My team (or the home side of a matchup I am not in). */
  left: Side;
  right: Side;
  /** Seasons by team id (lib/matchup-compare teamSeasons). */
  seasons: ReadonlyMap<string, TeamSeason>;
  /** The league's schedule, for the meetings this season; omitted while it loads. */
  schedule?: readonly Schemas['ScheduleWeek'][];
  /**
   * Whether the meetings' inputs (the schedule and the score history) are
   * still loading or failed; defaults to pending until a schedule is given.
   */
  meetingsStatus?: 'ready' | 'pending' | 'error';
}

const startersOf = (side: Side) => ('starters' in side ? side.starters : null);

/**
 * The two teams side by side under the score: league position, record,
 * current run, last five, average points for and against, best gameweek
 * and start/sit accuracy, the better side of each row on a green tint (and
 * the longer of a pair of bars); once lineups lock, starters played and who
 * is yet to play; then their meetings this season.
 */
export function H2HComparison({ left, right, seasons, schedule, meetingsStatus }: Props) {
  const { colors, spacing } = useTheme();
  const lt = teamOf(left);
  const rt = teamOf(right);
  const rows = compareSeasons(
    lt ? seasons.get(lt.id) : undefined,
    rt ? seasons.get(rt.id) : undefined,
  );
  const played = playedRow(startersOf(left), startersOf(right));
  const meetings = lt && rt ? meetingsOf(schedule, lt.id, rt.id, seasons) : null;
  const status = meetingsStatus ?? (schedule ? 'ready' : 'pending');
  const names = { left: sideName(left), right: sideName(right) };
  return (
    <Card testID="h2h-comparison" style={{ gap: spacing.sm, paddingVertical: spacing.md }}>
      <AppText variant="eyebrow" muted style={{ textAlign: 'center' }} accessibilityRole="header">
        Head to head
      </AppText>
      {rows.map((r) => (
        <Row key={r.key} row={r} names={names} />
      ))}
      {played ? (
        <View
          style={{
            gap: spacing.sm,
            borderTopWidth: 1,
            borderTopColor: colors.border,
            paddingTop: spacing.sm,
          }}
        >
          <Row row={played} names={names} />
          <ToPlayRow
            left={left as Schemas['MatchupDetailSide']}
            right={right as Schemas['MatchupDetailSide']}
          />
        </View>
      ) : null}
      {meetings ? <Meetings meetings={meetings} status={status} name={names.left} /> : null}
    </Card>
  );
}

function rowLabel(row: CompareRow, names: { left: string; right: string }) {
  const value = (v: string) => (row.form ? (v === '–' ? 'no results' : v) : v);
  const better = row.better ? `. Better: ${names[row.better]}` : '';
  return `${row.label}: ${names.left} ${value(row.left)}, ${names.right} ${value(row.right)}${better}`;
}

function Row({ row, names }: { row: CompareRow; names: { left: string; right: string } }) {
  const { spacing } = useTheme();
  return (
    <View
      testID={`compare-row-${row.key}`}
      accessible
      accessibilityLabel={rowLabel(row, names)}
      style={{ gap: spacing.xs }}
    >
      <View style={{ flexDirection: 'row', alignItems: 'center', gap: spacing.xs }}>
        <Cell row={row} side="left" />
        <AppText
          variant="eyebrow"
          muted
          numberOfLines={1}
          style={{ flexShrink: 1, textAlign: 'center' }}
        >
          {row.label}
        </AppText>
        <Cell row={row} side="right" />
      </View>
      {row.bars ? (
        <Bars bars={row.bars} better={row.better} testID={`compare-${row.key}-bars`} />
      ) : null}
    </View>
  );
}

/** One side's value; the better side's sits on a green tint, in green. */
function Cell({ row, side }: { row: CompareRow; side: 'left' | 'right' }) {
  const { colors, radii } = useTheme();
  const better = row.better === side;
  const form = row.form?.[side];
  return (
    <View
      style={{
        flex: 1,
        minWidth: 0,
        alignItems: side === 'left' ? 'flex-start' : 'flex-end',
      }}
    >
      <View
        testID={`compare-${row.key}-${side}`}
        aria-hidden
        style={{
          paddingHorizontal: 6,
          paddingVertical: 2,
          borderRadius: radii.sm - 2,
          backgroundColor: better ? tint(colors.win, colors.surface) : 'transparent',
        }}
      >
        {form && form.length > 0 ? (
          <FormSquares form={form} />
        ) : (
          <AppText
            variant="meta"
            weight="bold"
            numeric
            numberOfLines={1}
            color={better ? colors.win : undefined}
          >
            {row[side]}
          </AppText>
        )}
      </View>
    </View>
  );
}

/** Mirrored bars meeting in the middle, each side's length its share of the larger value. */
function Bars({
  bars,
  better,
  testID,
}: {
  bars: { left: number; right: number };
  better: Better;
  testID: string;
}) {
  const { colors } = useTheme();
  const half = (side: 'left' | 'right') => (
    <View
      style={{
        flex: 1,
        flexDirection: 'row',
        justifyContent: side === 'left' ? 'flex-end' : 'flex-start',
      }}
    >
      <View
        testID={`${testID}-${side}`}
        style={{
          width: `${Math.round(bars[side] * 100)}%`,
          height: 4,
          borderRadius: 2,
          backgroundColor: better === side ? colors.win : colors.textSubtle,
        }}
      />
    </View>
  );
  return (
    <View aria-hidden style={{ flexDirection: 'row', gap: 4 }}>
      {half('left')}
      {half('right')}
    </View>
  );
}

function Meetings({
  meetings,
  status,
  name,
}: {
  meetings: ReturnType<typeof meetingsOf>;
  status: 'ready' | 'pending' | 'error';
  name: string;
}) {
  const { colors, spacing } = useTheme();
  const record = meetingsRecord(meetings);
  const ready = status === 'ready';
  return (
    <View
      testID="h2h-meetings"
      style={{
        gap: spacing.xs,
        borderTopWidth: 1,
        borderTopColor: colors.border,
        paddingTop: spacing.sm,
      }}
    >
      <View
        style={{ flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between' }}
        accessible={ready && meetings.length > 0}
        accessibilityLabel={
          ready && meetings.length > 0 ? `Meetings this season: ${name} ${record}` : undefined
        }
      >
        <AppText variant="eyebrow" muted>
          Meetings this season
        </AppText>
        {ready && meetings.length > 0 ? (
          <AppText variant="meta" weight="bold" numeric testID="h2h-meetings-record">
            {record}
          </AppText>
        ) : null}
      </View>
      {status === 'pending' ? null : status === 'error' ? (
        <AppText variant="meta" subtle testID="h2h-meetings-error">
          Meetings unavailable
        </AppText>
      ) : meetings.length === 0 ? (
        <AppText variant="meta" subtle testID="h2h-meetings-none">
          No meetings yet this season
        </AppText>
      ) : (
        meetings.map((m) => (
          <View
            key={m.gameweek}
            testID={`h2h-meeting-${m.gameweek}`}
            accessible
            accessibilityLabel={`Gameweek ${m.gameweek}: ${name} ${m.mine}, opponent ${m.theirs}, ${
              m.result === 'W' ? 'won' : m.result === 'L' ? 'lost' : 'drew'
            }`}
            style={{ flexDirection: 'row', alignItems: 'center', gap: spacing.sm }}
          >
            <AppText variant="meta" muted numeric style={{ width: 48 }}>
              {`GW ${m.gameweek}`}
            </AppText>
            <AppText variant="meta" weight="bold" numeric style={{ flex: 1, textAlign: 'center' }}>
              {`${m.mine} – ${m.theirs}`}
            </AppText>
            <View style={{ width: 48, alignItems: 'flex-end' }}>
              <ResultChip result={m.result} testID={`h2h-meeting-${m.gameweek}-result`} />
            </View>
          </View>
        ))
      )}
    </View>
  );
}
