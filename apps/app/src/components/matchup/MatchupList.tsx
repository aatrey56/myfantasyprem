import type { Schemas } from '@myfantasyprem/api-client';
import { QueryClientContext } from '@tanstack/react-query';
import { useContext, type ComponentProps } from 'react';
import { Pressable, useWindowDimensions, View } from 'react-native';

import { AppText, MAX_FONT_SCALE } from '../AppText';
import { pressFeedback, type PressState } from '../pressable';
import { PressableLink } from '../PressableLink';
import { WinChanceBar } from '../projections/WinChance';
import { Emblem, HeroBars, heroCentreWidth, RecordText, ResultChip, Subline } from './MatchupHero';
import { queryKeys } from '@/api/hooks';
import { usePressPrefetch } from '@/api/prefetch';
import {
  leadOf,
  orient,
  resultFor,
  scoreStateLabel,
  sideName,
  sidePoints,
  teamOf,
  teamRecords,
  type AnySide,
  type TeamRecord,
} from '@/lib/matchup';
import { lineHeights, useTheme } from '@/theme';

type Side = AnySide;

interface Props {
  leagueId: string;
  matchups: readonly (Schemas['MatchupSummary'] | Schemas['ScheduledMatchup'])[];
  myTeamId?: string;
  /** The matchup open on screen, highlighted. */
  selectedId?: string;
  /** Record, streak and rank by team id; read from the cached league home when omitted. */
  records?: ReadonlyMap<string, TeamRecord>;
  /** Two cards a row (wide screens). */
  columns?: 1 | 2;
  /** Win odds by matchup id (ADR 0014): a win-chance bar under each card's names. */
  odds?: ReadonlyMap<string, Schemas['MatchupOdds']>;
  testID?: string;
  /** Given: a card selects its matchup in place (the Match tab's header) instead of opening it. */
  onSelect?: (matchupId: string) => void;
  /** The Match tab's list: a line per team (rank, name, record and run, score) and the state. */
  compact?: boolean;
}

/**
 * A gameweek's matchups as compact hero cards: round avatars at the outer
 * edges (a medal for the top three), each side's share of the live points
 * as bars growing toward a `VS` square, the scores at the bars' inner ends,
 * then bold names with manager, record, streak and rank, and the win chance
 * when odds are given. Scheduled matchups (no scores yet) show empty bars. Each
 * card opens the matchup; mine and the open one have an accent border.
 * `compact` cards are a line per team instead (CompactBody), mine marked
 * by an accent edge and the open one by its border.
 */
export function MatchupList({
  leagueId,
  matchups,
  myTeamId,
  selectedId,
  records,
  columns = 1,
  odds,
  testID,
  onSelect,
  compact = false,
}: Props) {
  const { colors, spacing, radii } = useTheme();
  // The league home is already cached on every screen that lists matchups;
  // read its standings passively instead of starting another query.
  const client = useContext(QueryClientContext);
  const cached = client?.getQueryData<{ data: Schemas['LeagueHome'] }>(queryKeys.league(leagueId));
  const lines = records ?? teamRecords(cached?.data?.standings);
  const prefetch = usePressPrefetch();
  return (
    <View
      testID={testID}
      style={
        columns === 2
          ? { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm }
          : { gap: spacing.sm }
      }
    >
      {matchups.map((m) => {
        const { left, right } = orient<Side>(m, myTeamId);
        const state: Schemas['ScoreState'] = 'state' in m ? m.state : 'upcoming';
        const lp = sidePoints(left);
        const rp = sidePoints(right);
        const live = state === 'live';
        const mine =
          myTeamId !== undefined &&
          (teamOf(left)?.id === myTeamId || teamOf(right)?.id === myTeamId);
        const label = compact
          ? compactLabel(left, right, lp, rp, state, lines, mine)
          : `${sideName(left)} ${lp ?? ''} versus ${sideName(right)} ${rp ?? ''}${
              live ? ', live' : ''
            }`;
        const score = (
          pts: number | null,
          other: number | null,
          res: ReturnType<typeof resultFor>,
          side: 'left' | 'right',
        ) =>
          pts === null ? null : (
            <View
              style={{
                flexDirection: side === 'left' ? 'row' : 'row-reverse',
                alignItems: 'center',
                gap: spacing.xs,
              }}
            >
              <ResultChip result={res} testID={`matchup-row-${m.id}-${side}-result`} />
              <AppText
                variant="heading"
                numeric
                weight="bold"
                muted={leadOf(pts, other) === 'trail'}
              >
                {String(pts)}
              </AppText>
            </View>
          );
        const highlighted = selectedId === m.id || mine;
        if (compact) {
          return (
            <Card
              key={m.id}
              href={`/leagues/${leagueId}/matchup/${m.gameweek}/${m.id}`}
              onSelect={onSelect ? () => onSelect(m.id) : undefined}
              testID={`matchup-row-${m.id}`}
              onPressIn={() => prefetch.matchup(leagueId, m.gameweek, m.id)}
              accessibilityLabel={label}
              accessibilityState={{ selected: selectedId === m.id }}
              aria-current={selectedId === m.id ? 'true' : undefined}
              style={(s: PressState) => [
                {
                  flexDirection: 'row',
                  alignItems: 'center',
                  gap: spacing.sm,
                  paddingVertical: spacing.sm,
                  paddingRight: spacing.md,
                  // Mine: a thick accent edge; the open one: an accent border.
                  paddingLeft: mine ? spacing.md - 3 : spacing.md,
                  ...(columns === 2 ? { flexBasis: '48%', flexGrow: 1 } : null),
                  borderRadius: radii.md,
                  borderWidth: 1,
                  borderLeftWidth: mine ? 4 : 1,
                  borderColor: selectedId === m.id ? colors.accent : colors.border,
                  borderLeftColor: mine || selectedId === m.id ? colors.accent : colors.border,
                  backgroundColor: selectedId === m.id ? colors.surfaceRaised : colors.surface,
                },
                ...pressFeedback(colors, s),
              ]}
            >
              <CompactBody
                id={m.id}
                left={left}
                right={right}
                lp={lp}
                rp={rp}
                state={state}
                records={lines}
              />
            </Card>
          );
        }
        return (
          <Card
            key={m.id}
            href={`/leagues/${leagueId}/matchup/${m.gameweek}/${m.id}`}
            onSelect={onSelect ? () => onSelect(m.id) : undefined}
            testID={`matchup-row-${m.id}`}
            onPressIn={() => prefetch.matchup(leagueId, m.gameweek, m.id)}
            accessibilityLabel={label}
            accessibilityState={{ selected: selectedId === m.id }}
            style={(s: PressState) => [
              {
                gap: spacing.sm,
                padding: spacing.md,
                // Two a row: half the width less half the gap.
                ...(columns === 2 ? { flexBasis: '48%', flexGrow: 1 } : null),
                borderRadius: radii.lg,
                borderWidth: 1,
                borderColor: highlighted ? colors.accent : colors.border,
                backgroundColor: colors.surface,
              },
              ...pressFeedback(colors, s),
            ]}
          >
            <HeroBars
              left={left}
              right={right}
              leftPoints={lp}
              rightPoints={rp}
              size="sm"
              records={lines}
              leftInner={score(lp, rp, resultFor(lp, rp, state), 'left')}
              rightInner={score(rp, lp, resultFor(rp, lp, state), 'right')}
              emblem={
                <Emblem size="sm" highlight={live}>
                  {live ? (
                    <View
                      aria-hidden
                      style={{
                        width: 6,
                        height: 6,
                        borderRadius: 3,
                        backgroundColor: colors.accent,
                        marginBottom: 1,
                      }}
                    />
                  ) : null}
                  <AppText variant="eyebrow" muted>
                    VS
                  </AppText>
                </Emblem>
              }
            />
            <View style={{ flexDirection: 'row', alignItems: 'flex-start' }}>
              <Names side={left} records={lines} align="left" />
              <View style={{ width: heroCentreWidth('sm') }} />
              <Names side={right} records={lines} align="right" />
            </View>
            <WinChanceBar
              odds={odds?.get(m.id)}
              leftIsHome={left === m.home}
              compact
              testID={`win-chance-${m.id}`}
            />
          </Card>
        );
      })}
    </View>
  );
}

/** A matchup card: a link to the matchup, or a button that selects it in place. */
function Card({
  href,
  onSelect,
  ...rest
}: Omit<ComponentProps<typeof PressableLink>, 'onPress'> & { onSelect?: () => void }) {
  return onSelect ? (
    <Pressable accessibilityRole="button" {...rest} onPress={onSelect} />
  ) : (
    <PressableLink href={href} {...rest} />
  );
}

/**
 * Two lines of team name at the system text size (capped as body text is),
 * so a larger text setting never clips the second line.
 */
export function nameMinHeight(fontScale: number): number {
  const scale = Math.min(
    MAX_FONT_SCALE.body,
    Math.max(1, Number.isFinite(fontScale) ? fontScale : 1),
  );
  return Math.ceil(lineHeights.body * scale) * 2;
}

function Names({
  side,
  records,
  align,
}: {
  side: Side;
  records: ReadonlyMap<string, TeamRecord>;
  align: 'left' | 'right';
}) {
  const { fontScale } = useWindowDimensions();
  return (
    <View
      style={{
        flex: 1,
        minWidth: 0,
        gap: 2,
        alignItems: align === 'left' ? 'flex-start' : 'flex-end',
      }}
    >
      {/* Two lines kept for the name, so both sides' sublines line up and
          every card in a row is as tall as the next. */}
      <AppText
        weight="bold"
        numberOfLines={2}
        testID={`matchup-name-${align}`}
        style={{ textAlign: align, maxWidth: '100%', minHeight: nameMinHeight(fontScale) }}
      >
        {sideName(side)}
      </AppText>
      <Subline side={side} records={records} align={align} stacked />
    </View>
  );
}

const STATE_WIDTH = 44;

/** `Sunday League Heroes, 6th, 3-0-3, lost 2 in a row, 12` (a compact card's side, in words). */
function sideWords(side: Side, pts: number | null, records: ReadonlyMap<string, TeamRecord>) {
  const team = teamOf(side);
  const rec = team ? records.get(team.id) : undefined;
  const run = rec?.streak
    ? rec.streak.result === 'W'
      ? `won ${rec.streak.count} in a row`
      : rec.streak.result === 'L'
        ? `lost ${rec.streak.count} in a row`
        : rec.streak.result === 'D'
          ? `drew ${rec.streak.count} in a row`
          : ''
    : '';
  return [
    sideName(side),
    rec ? `position ${rec.rank}` : '',
    rec ? `record ${rec.record}` : '',
    run,
    pts === null ? '' : `${pts} points`,
  ]
    .filter(Boolean)
    .join(', ');
}

function compactLabel(
  left: Side,
  right: Side,
  lp: number | null,
  rp: number | null,
  state: Schemas['ScoreState'],
  records: ReadonlyMap<string, TeamRecord>,
  mine: boolean,
) {
  const st = scoreStateLabel(state).label;
  return `${sideWords(left, lp, records)}; versus ${sideWords(right, rp, records)}. ${st}${
    mine ? '. Your matchup' : ''
  }`;
}

/**
 * A compact card's body: a line per team (league position, name, record
 * with the current run, score; the side behind muted) and the score state
 * on the right (`vs` before kickoff).
 */
function CompactBody({
  id,
  left,
  right,
  lp,
  rp,
  state,
  records,
}: {
  id: string;
  left: Side;
  right: Side;
  lp: number | null;
  rp: number | null;
  state: Schemas['ScoreState'];
  records: ReadonlyMap<string, TeamRecord>;
}) {
  const { colors, spacing } = useTheme();
  const st = scoreStateLabel(state);
  const live = state === 'live';
  return (
    <>
      <View style={{ flex: 1, minWidth: 0, gap: spacing.xxs }}>
        <TeamLine id={id} side={left} pts={lp} other={rp} records={records} align="left" />
        <TeamLine id={id} side={right} pts={rp} other={lp} records={records} align="right" />
      </View>
      <View
        style={{
          width: STATE_WIDTH,
          alignSelf: 'stretch',
          alignItems: 'center',
          justifyContent: 'center',
          gap: 2,
          borderLeftWidth: 1,
          borderLeftColor: colors.border,
          paddingLeft: spacing.xs,
        }}
      >
        {live ? (
          <View
            aria-hidden
            style={{ width: 6, height: 6, borderRadius: 3, backgroundColor: colors.accent }}
          />
        ) : null}
        <AppText
          variant="eyebrow"
          numberOfLines={1}
          color={live ? colors.accentBright : undefined}
          muted={!live}
          testID={`matchup-state-${id}`}
          style={{ fontSize: 10 }}
        >
          {state === 'upcoming' ? 'vs' : st.label}
        </AppText>
      </View>
    </>
  );
}

function TeamLine({
  id,
  side,
  pts,
  other,
  records,
  align,
}: {
  id: string;
  side: Side;
  pts: number | null;
  other: number | null;
  records: ReadonlyMap<string, TeamRecord>;
  align: 'left' | 'right';
}) {
  const { spacing } = useTheme();
  const team = teamOf(side);
  const rec = team ? records.get(team.id) : undefined;
  return (
    <View style={{ flexDirection: 'row', alignItems: 'center', gap: spacing.sm, minHeight: 24 }}>
      <AppText variant="meta" muted numeric style={{ width: 28 }} testID={`matchup-rank-${align}`}>
        {rec ? `#${rec.rank}` : ''}
      </AppText>
      <View style={{ flex: 1, minWidth: 0 }}>
        <AppText weight="bold" numberOfLines={1} testID={`matchup-name-${align}`}>
          {sideName(side)}
        </AppText>
      </View>
      {rec ? (
        <RecordText
          rec={rec}
          rank={false}
          testID={`matchup-record-${align}`}
          style={{ flexShrink: 0 }}
        />
      ) : side.kind === 'average' ? (
        <AppText variant="meta" subtle>
          Average
        </AppText>
      ) : null}
      <AppText
        weight="bold"
        numeric
        muted={leadOf(pts, other) === 'trail'}
        style={{ minWidth: 28, textAlign: 'right' }}
        testID={`matchup-points-${id}-${align}`}
      >
        {pts === null ? '' : String(pts)}
      </AppText>
    </View>
  );
}
