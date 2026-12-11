import type { Schemas } from '@myfantasyprem/api-client';
import { useMemo, useRef, useState, type ReactNode } from 'react';
import { Pressable, ScrollView, View } from 'react-native';

import { AppText } from '../AppText';
import { Card } from '../Card';
import { EmptyState } from '../EmptyState';
import { Calendar, ChevronLeft, Swords } from '../icons';
import { pressFeedback, type PressState } from '../pressable';
import { QueryStatus } from '../QueryStatus';
import { Screen } from '../Screen';
import { SectionHeader } from '../SectionHeader';
import { Skeleton, SkeletonRows } from '../Skeleton';
import { MatchupProjection } from '../projections/MatchupProjection';
import { GameweekSwitcher } from '../team/GameweekSwitcher';
import { GameweekPicker } from './GameweekPicker';
import { H2HComparison } from './H2HComparison';
import { MatchupDetailView } from './MatchupDetailView';
import { MatchupList } from './MatchupList';
import { MatchupPreviewView } from './MatchupPreviewView';
import { ScoreHeader } from './ScoreHeader';
import { useFreshness } from '@/api/freshness';
import {
  useLeagueContext,
  useMatchup,
  useMatchupPreview,
  useMatchups,
  useSchedule,
} from '@/api/hooks';
import { usePrefetchAdjacentGameweeks } from '@/api/prefetch';
import { useLeagueProjections, useStartSit } from '@/api/projections';
import { useLayout } from '@/hooks/useLayout';
import { useScrollToTop } from '@/hooks/useScrollToTop';
import {
  findMyMatchup,
  leagueGameweek,
  matchupUpcoming,
  orient,
  teamRecords,
  type TeamRecord,
} from '@/lib/matchup';
import { matchupOrder } from '@/lib/matchup-labels';
import { teamSeasons, type TeamSeason } from '@/lib/matchup-compare';
import { useTheme } from '@/theme';

interface Props {
  leagueId: string;
  /** The gameweek to show; undefined means the current one. */
  gameweek?: number;
  /** A specific matchup; undefined means mine (or the first) in the gameweek. */
  matchupId?: string;
  /** Present on the tab's index: the gameweek stepper. */
  onChangeGameweek?: (gw: number) => void;
}

/**
 * The Matchup tab: no page title; my matchup (or the one picked from the
 * list) right under the league tabs as the score header with the gameweek
 * picker, then the two teams compared side by side (H2HComparison); then
 * the starters head to head with the `‹ GW 7 ›` stepper on the right of
 * their heading, and every matchup in the gameweek as compact cards that
 * pick the one on top. Upcoming gameweeks show the pairings from the
 * schedule. Polls while scores are live, only while this screen has focus
 * (the query hooks).
 */
export function MatchupScreen({ leagueId, gameweek, matchupId, onChangeGameweek }: Props) {
  const { spacing } = useTheme();
  const { width } = useLayout();
  const home = useLeagueContext(leagueId);
  const h = home.data?.data;
  const inSeason = h?.league.status === 'in_season' || h?.league.status === 'complete';
  const current = h ? leagueGameweek(h) : undefined;
  // A gameweek from the URL outside the league's (before a mid-season
  // league started) opens its nearest one.
  const gw =
    gameweek !== undefined && h
      ? Math.min(Math.max(gameweek, h.settings.startGameweek), h.settings.endGameweek)
      : (gameweek ?? current);
  const upcoming = gw !== undefined && h !== undefined && matchupUpcoming(h, gw);
  const myTeamId = h?.viewer.team?.id;

  const list = useMatchups(leagueId, inSeason && !upcoming ? gw : undefined);
  // Upcoming pairings, and every gameweek's for the meetings this season.
  const schedule = useSchedule(leagueId, inSeason);
  const summaries = list.data?.data;
  // Every matchup, mine first. A card in the list picks one for this
  // gameweek; another gameweek opens on mine.
  const order = useMemo(
    () => (summaries ? matchupOrder(summaries, myTeamId) : []),
    [summaries, myTeamId],
  );
  const [picked, setPicked] = useState<{ gw: number; id: string } | null>(null);
  const pickedId =
    picked && picked.gw === gw && order.some((m) => m.id === picked.id) ? picked.id : undefined;
  const chosen = pickedId ?? matchupId ?? order[0]?.id;
  // Right after a gameweek step the list still shows the last gameweek's
  // matchups (kept while the new ones load): wait for it, rather than ask
  // for an old matchup id in the new gameweek. The last matchup stays up.
  const listSettled = matchupId !== undefined || !list.isPlaceholderData;
  const detail = useMatchup(
    leagueId,
    chosen && gw !== undefined && listSettled ? gw : NaN,
    chosen ?? '',
  );
  // A jump within the gameweek to a matchup still loading keeps the last
  // one as placeholder: show the skeleton, not its lineups under the new
  // header. A gameweek step still keeps the last matchup up.
  const otherMatchup =
    detail.isPlaceholderData && detail.data?.data.gameweek === gw && detail.data.data.id !== chosen;
  usePrefetchAdjacentGameweeks(leagueId, inSeason ? gw : undefined);
  // A future gameweek: the schedule's pairings on top, and the open one's
  // squads and fixtures (no scores).
  const week = upcoming ? schedule.data?.data.find((w) => w.gameweek === gw) : undefined;
  const upOrder = useMemo(
    () =>
      week
        ? matchupOrder(
            week.matchups.map((m) => ({ ...m, state: 'upcoming' as const })),
            myTeamId,
          )
        : [],
    [week, myTeamId],
  );
  const upChosen =
    (picked && picked.gw === gw && upOrder.some((m) => m.id === picked.id)
      ? picked.id
      : undefined) ??
    (matchupId && upOrder.some((m) => m.id === matchupId) ? matchupId : undefined) ??
    upOrder[0]?.id;
  const preview = useMatchupPreview(
    leagueId,
    upcoming && gw !== undefined ? gw : NaN,
    upChosen ?? '',
  );
  const otherPreview = preview.isPlaceholderData && preview.data?.data.id !== upChosen;
  // The scroll follows what shows: a future gameweek's preview, else the
  // scored matchup.
  const active = upcoming ? preview : detail;
  const activeReady = upcoming ? !otherPreview : !otherMatchup;
  const scrollRef = useRef<ScrollView>(null);
  const scrollToTop = useScrollToTop(scrollRef, activeReady, active.data);
  const select = (id: string, toTop = false) => {
    if (gw === undefined) return;
    setPicked({ gw, id });
    if (toTop) scrollToTop(activeReady && active.data?.data.id === id);
  };
  const startSit = useStartSit(leagueId, inSeason);
  const seasons = useMemo(
    () => teamSeasons(h?.standings, startSit.data?.data),
    [h?.standings, startSit.data?.data],
  );
  // The meetings need both the schedule and the score history.
  const meetingsStatus: 'ready' | 'pending' | 'error' =
    schedule.isError || startSit.isError
      ? 'error'
      : schedule.isPending || startSit.isPending
        ? 'pending'
        : 'ready';
  const freshness = useFreshness(upcoming ? preview : chosen ? detail : list);

  const records = useMemo(() => teamRecords(h?.standings), [h?.standings]);
  // Expected and win chance before and during the gameweek (ADR 0014).
  const past = gw !== undefined && current !== undefined && gw < current;
  const projections = useLeagueProjections(leagueId, inSeason && !past ? gw : undefined);
  const projected = projections.data?.data;
  const wide = width >= 1240;

  const stepper =
    gw !== undefined && h && onChangeGameweek ? (
      <GameweekSwitcher
        gameweek={gw}
        min={h.settings.startGameweek}
        max={h.settings.endGameweek}
        onChange={onChangeGameweek}
      />
    ) : null;
  // The header's GW badge opens the gameweek picker.
  const emblem =
    h && onChangeGameweek
      ? (g: number, live: boolean) => (
          <GameweekPicker
            gameweek={g}
            min={h.settings.startGameweek}
            max={h.settings.endGameweek}
            current={current}
            live={live}
            onChange={onChangeGameweek}
          />
        )
      : undefined;
  // The stepper sits on the starters heading once the matchup shows, else on
  // the gameweek's matchups heading (or alone while neither is on screen).
  const detailShown = Boolean(chosen && detail.data);

  let content;
  if (home.data && !inSeason) {
    content = (
      <Card>
        <EmptyState
          icon={Swords}
          title="Matchups start after the draft"
          body="Once every squad is drafted, each gameweek pairs you with another manager here."
          testID="matchup-preseason"
        />
      </Card>
    );
  } else if (upcoming && gw !== undefined) {
    content = (
      <QueryStatus query={schedule}>
        {() => {
          if (!week || week.matchups.length === 0) {
            return (
              <>
                <Card>
                  <EmptyState icon={Calendar} title={`No matchups in GW ${gw}`} />
                </Card>
                {stepper ? <View style={{ alignItems: 'flex-end' }}>{stepper}</View> : null}
              </>
            );
          }
          const pairing = upOrder.find((m) => m.id === upChosen);
          const mine = findMyMatchup(upOrder, myTeamId);
          const hero = pairing ? (
            <MatchHero
              leagueId={leagueId}
              matchup={pairing}
              myTeamId={myTeamId}
              records={records}
              seasons={seasons}
              schedule={schedule.data?.data}
              meetingsStatus={meetingsStatus}
              emblem={emblem}
              onBackToMine={mine && mine.id !== pairing.id ? () => select(mine.id) : undefined}
              preview
            />
          ) : null;
          const previewLoading = (
            <Card flush>
              <SkeletonRows count={6} />
            </Card>
          );
          // Like the scored branch: another pairing's preview held over while
          // this one loads shows the skeleton, not the wrong squads.
          const main = otherPreview ? (
            previewLoading
          ) : (
            <QueryStatus query={preview} loading={previewLoading}>
              {({ data }) => (
                <MatchupPreviewView
                  preview={data}
                  myTeamId={myTeamId}
                  stepper={stepper}
                  projection={(sides) => (
                    <MatchupProjection projections={projected} matchupId={data.id} {...sides} />
                  )}
                />
              )}
            </QueryStatus>
          );
          const others = (
            <View style={{ gap: spacing.xs }}>
              <SectionHeader title={`GW ${gw} matchups`} />
              <MatchupList
                leagueId={leagueId}
                matchups={week.matchups}
                myTeamId={myTeamId}
                selectedId={upChosen}
                records={records}
                onSelect={(id) => select(id, true)}
                testID="matchup-list"
                compact
              />
            </View>
          );
          return wide ? (
            <View style={{ flexDirection: 'row', alignItems: 'flex-start', gap: spacing.lg }}>
              <View style={{ flex: 1, minWidth: 0, gap: spacing.lg }}>
                {hero}
                {main}
              </View>
              <View style={{ width: 300 }}>{others}</View>
            </View>
          ) : (
            <>
              {hero}
              {main}
              {others}
            </>
          );
        }}
      </QueryStatus>
    );
  } else {
    // The open matchup's detail once it is the one picked (live scores and
    // lineups), else its summary from the list while it loads.
    const summary = order.find((m) => m.id === chosen);
    const source = detail.data && detail.data.data.id === chosen ? detail.data.data : summary;
    const mine = findMyMatchup(order, myTeamId);
    const hero =
      source && gw !== undefined ? (
        <MatchHero
          leagueId={leagueId}
          matchup={source}
          myTeamId={myTeamId}
          records={records}
          seasons={seasons}
          schedule={schedule.data?.data}
          meetingsStatus={meetingsStatus}
          emblem={emblem}
          onBackToMine={mine && mine.id !== source.id ? () => select(mine.id) : undefined}
        />
      ) : null;
    const loading = (
      <View style={{ gap: spacing.md }} testID="loading">
        <Skeleton height={150} radius={16} />
        <Card flush>
          <SkeletonRows count={6} />
        </Card>
      </View>
    );
    const main = otherMatchup ? (
      loading
    ) : chosen ? (
      <QueryStatus query={detail} loading={loading}>
        {({ data }) => (
          <MatchupDetailView
            leagueId={leagueId}
            detail={data}
            myTeamId={myTeamId}
            records={records}
            stepper={stepper}
            projections={projected}
            hideHeader={hero !== null}
          />
        )}
      </QueryStatus>
    ) : (
      <QueryStatus query={list}>
        {() => (
          <Card>
            <EmptyState icon={Swords} title={`No matchups in GW ${gw}`} />
          </Card>
        )}
      </QueryStatus>
    );
    const others = summaries ? (
      <View style={{ gap: spacing.xs }}>
        <SectionHeader title={`GW ${gw} matchups`} right={detailShown ? undefined : stepper} />
        <MatchupList
          leagueId={leagueId}
          matchups={summaries}
          myTeamId={myTeamId}
          selectedId={chosen}
          records={records}
          onSelect={(id) => select(id, true)}
          testID="matchup-list"
          compact
        />
      </View>
    ) : !detailShown && stepper ? (
      <View style={{ alignItems: 'flex-end' }}>{stepper}</View>
    ) : null;
    content = wide ? (
      <View style={{ flexDirection: 'row', alignItems: 'flex-start', gap: spacing.lg }}>
        <View style={{ flex: 1, minWidth: 0, gap: spacing.lg }}>
          {hero}
          {main}
        </View>
        <View style={{ width: 300 }}>{others}</View>
      </View>
    ) : (
      <>
        {hero}
        {main}
        {others}
      </>
    );
  }

  return (
    <Screen title="Matchup" hideHeader freshness={freshness} scrollRef={scrollRef}>
      {home.isPending ? (
        <View style={{ gap: spacing.md }} testID="loading">
          <Skeleton height={190} radius={16} />
          <Card flush>
            <SkeletonRows count={6} />
          </Card>
        </View>
      ) : home.data ? (
        content
      ) : (
        <QueryStatus query={home}>{() => null}</QueryStatus>
      )}
    </Screen>
  );
}

/**
 * The top of the tab: the open matchup's score header (the GW badge picks
 * the gameweek) and the two teams compared under it, mine on the left. On
 * another manager's matchup, a link back to mine.
 */
function MatchHero({
  leagueId,
  matchup,
  myTeamId,
  records,
  seasons,
  schedule,
  meetingsStatus,
  emblem,
  onBackToMine,
  preview = false,
}: {
  leagueId: string;
  matchup: Schemas['MatchupDetail'] | Schemas['MatchupSummary'] | Schemas['ScheduledMatchup'];
  myTeamId?: string;
  records: ReadonlyMap<string, TeamRecord>;
  seasons: ReadonlyMap<string, TeamSeason>;
  schedule?: readonly Schemas['ScheduleWeek'][];
  meetingsStatus?: 'ready' | 'pending' | 'error';
  emblem?: (gameweek: number, live: boolean) => ReactNode;
  onBackToMine?: () => void;
  /** A future gameweek: no scores, so no points-share bar. */
  preview?: boolean;
}) {
  const { colors, spacing, radii } = useTheme();
  const state: Schemas['ScoreState'] = 'state' in matchup ? matchup.state : 'upcoming';
  // A scheduled pairing has no scores: its sides show a dash in the header.
  const { left, right } = orient<Schemas['MatchupDetailSide'] | Schemas['MatchupSide']>(
    matchup as Schemas['MatchupSummary'],
    myTeamId,
  );
  return (
    <View style={{ gap: spacing.sm }} testID="matchup-hero">
      {onBackToMine ? (
        <Pressable
          testID="back-to-my-matchup"
          accessibilityRole="button"
          accessibilityLabel="Back to your matchup"
          onPress={onBackToMine}
          style={(s: PressState) => [
            {
              flexDirection: 'row',
              alignItems: 'center',
              alignSelf: 'flex-start',
              gap: spacing.xxs,
              minHeight: 44,
              paddingRight: spacing.sm,
              borderRadius: radii.sm,
            },
            ...pressFeedback(colors, s),
          ]}
        >
          <ChevronLeft size={16} color={colors.accent} />
          <AppText variant="meta" weight="semibold" accent>
            Your matchup
          </AppText>
        </Pressable>
      ) : null}
      <ScoreHeader
        leagueId={leagueId}
        left={left}
        right={right}
        state={state}
        gameweek={matchup.gameweek}
        records={records}
        toPlay={false}
        emblem={emblem?.(matchup.gameweek, state === 'live')}
        shareBar={!preview}
      />
      <H2HComparison
        left={left}
        right={right}
        seasons={seasons}
        schedule={schedule}
        meetingsStatus={meetingsStatus}
      />
    </View>
  );
}
