import type { Schemas } from '@myfantasyprem/api-client';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useRouter } from 'expo-router';
import { useEffect, useRef, useState } from 'react';
import { Platform, Pressable, View, type ViewStyle } from 'react-native';

import { AppText } from '../AppText';
import { ClubCrest, PositionBadge } from '../Badges';
import { Card } from '../Card';
import { Pill } from '../Chip';
import { EmptyState } from '../EmptyState';
import { OwnerChip } from '../OwnerChip';
import { CalendarX, Clock } from '../icons';
import { FixtureBreakdownSheet } from './FixtureBreakdownSheet';
import { RowActionsSheet } from './RowActionsSheet';
import { PlayerSheet } from '../players/PlayerCard';
import { playerCardLabel } from '../players/PlayerCardContext';
import { pressFeedback, type PressState } from '../pressable';
import { QueryStatus } from '../QueryStatus';
import { Screen } from '../Screen';
import { SectionHeader } from '../SectionHeader';
import { Skeleton, SkeletonRows } from '../Skeleton';
import { useMyLeagues } from '@/api/account-hooks';
import { useFreshness, useNow } from '@/api/freshness';
import { leagueHomeQuery, leaguePlayerQuery, matchupsQuery, useFixture } from '@/api/hooks';
import { useLayout } from '@/hooks/useLayout';
import {
  cardLeagueFor,
  matchEvents,
  mineCount,
  minutesText,
  ownerBadges,
  ownerChips,
  type MatchEvent,
} from '@/lib/fixture-detail';
import {
  currentOwnerId,
  leagueAllowsTrades,
  matchupHref,
  playersFocusHref,
  rowActions,
  rowOwnership,
  tradeHref,
  type RowActionKey,
  type RowOwnership,
} from '@/lib/fixture-row-actions';
import { haptics } from '@/lib/haptics';
import {
  fixtureA11yLabel,
  fixturePhase,
  fixtureStatusLabel,
  scoreText,
  winnerOf,
} from '@/lib/scores';
import { formatDateTime } from '@/lib/time';
import { tint, useTheme } from '@/theme';

type Player = Schemas['FixturePlayer'];

/** What a row can do: open the card (tap), its menu (long press), its points (tap on them). */
interface RowHandlers {
  open: (p: Player) => (() => void) | undefined;
  longPress: (p: Player) => (() => void) | undefined;
  points: (p: Player) => void;
}

/** A long press (iOS haptic touch, a held touch or click on the web): Sleeper's 450ms. */
const LONG_PRESS_MS = 450;

/**
 * A fixture's box score (SCORES → a fixture): the scoreboard, then each
 * club's players with what they did and their FPL points. Players on a
 * team in one of my leagues carry an owner chip; my own are
 * emphasised. A player opens his card in the league that has him (mine
 * first), else in my first league. A long press acts in that league:
 * someone else's player offers his matchup and a trade, mine my matchup,
 * a free agent opens him on the Players tab. The owners are as of the
 * fixture's gameweek: the matchup is that week's, but a trade (and the
 * free agent's focus) goes by who has him now. His points open their
 * breakdown. Polls while the gameweek is live and the screen has focus
 * (useFixture); an open breakdown follows the poll.
 */
export function FixtureScreen({ fixtureId }: { fixtureId: string }) {
  const { spacing } = useTheme();
  const { isWide } = useLayout();
  const fixture = useFixture(fixtureId);
  const freshness = useFreshness(fixture);
  const leagues = useMyLeagues();
  const router = useRouter();
  const queryClient = useQueryClient();
  const [card, setCard] = useState<{ playerId: string; leagueId: string } | null>(null);
  const [menu, setMenu] = useState<{ player: Player; own: RowOwnership } | null>(null);
  // The menu item waiting on its fetch (the matchup list).
  const [busy, setBusy] = useState<RowActionKey | null>(null);
  // Bumped when the menu closes or the screen unmounts: a fetch still in
  // flight then does nothing.
  const pickSeq = useRef(0);
  useEffect(
    () => () => {
      pickSeq.current++;
    },
    [],
  );
  // The breakdown's player by id: read from each poll, so it stays live.
  const [pointsId, setPointsId] = useState<string | null>(null);
  const firstLeague =
    leagues.data?.data.find(
      (r) => r.league.status === 'in_season' || r.league.status === 'complete',
    )?.league.id ?? null;
  const f = fixture.data?.data.fixture;
  const sides = fixture.data?.data;
  const pointsFor =
    (pointsId &&
      sides &&
      [...sides.home.players, ...sides.away.players].find((p) => p.player.id === pointsId)) ||
    null;
  // Another manager's player: a trade goes by the league now. In the
  // fixture's gameweek its owners are today's; otherwise his league card says.
  const other = menu?.own.kind === 'other' ? menu.own : null;
  const tradeHome = useQuery({
    ...leagueHomeQuery(other?.leagueId ?? ''),
    enabled: other !== null,
  });
  const home = other ? tradeHome.data?.data : undefined;
  const sameWeek =
    home !== undefined && f !== undefined && home.currentGameweek.number === f.gameweek;
  const tradeCard = useQuery({
    ...leaguePlayerQuery(other?.leagueId ?? '', menu?.player.player.id ?? ''),
    enabled: other !== null && home !== undefined && !sameWeek,
  });
  const canTrade =
    other !== null &&
    home !== undefined &&
    home.viewer.team != null &&
    leagueAllowsTrades(home) &&
    (sameWeek ||
      (tradeCard.data !== undefined && currentOwnerId(tradeCard.data.data) === other.teamId));
  const closeMenu = () => {
    pickSeq.current++;
    setBusy(null);
    setMenu(null);
  };
  /**
   * A free agent in the fixture's gameweek: if he still is (or that is this
   * week), the Players tab focused on him; signed since, his card.
   */
  const focusFree = async (leagueId: string, p: Player, gw: number) => {
    const n = ++pickSeq.current;
    const homeNow = await queryClient.ensureQueryData(leagueHomeQuery(leagueId)).then(
      (r) => r.data,
      () => undefined,
    );
    const card =
      homeNow && homeNow.currentGameweek.number === gw
        ? undefined
        : await queryClient.ensureQueryData(leaguePlayerQuery(leagueId, p.player.id)).then(
            (r) => r.data,
            () => undefined,
          );
    if (pickSeq.current !== n) return;
    if (card && currentOwnerId(card) !== null) setCard({ playerId: p.player.id, leagueId });
    else router.push(playersFocusHref(leagueId, p.player.id));
  };
  const open = (p: Player) => {
    const leagueId = cardLeagueFor(p.owners, firstLeague);
    return leagueId ? () => setCard({ playerId: p.player.id, leagueId }) : undefined;
  };
  const longPress = (p: Player) => {
    const own = rowOwnership(p.owners, firstLeague);
    if (!own) return undefined;
    return () => {
      haptics.light();
      if (own.kind === 'free') {
        if (f) void focusFree(own.leagueId, p, f.gameweek);
      } else setMenu({ player: p, own });
    };
  };
  const pick = (key: RowActionKey) => {
    if (!menu || !f || menu.own.kind === 'free' || busy) return;
    const { player, own } = menu;
    if (key === 'trade') {
      closeMenu();
      router.push(tradeHref(own.leagueId, own.teamId, player.player.id));
      return;
    }
    // The matchup of the fixture's gameweek: its list is likely cached from
    // the league's tabs; without it, the Match tab. The item spins meanwhile.
    const gw = f.gameweek;
    const n = ++pickSeq.current;
    setBusy(key);
    void queryClient
      .fetchQuery(matchupsQuery(own.leagueId, gw))
      .then(
        (r) => r.data,
        () => undefined,
      )
      .then((matchups) => {
        if (pickSeq.current !== n) return;
        closeMenu();
        router.push(matchupHref(own.leagueId, gw, matchups, own.teamId));
      });
  };
  const handlers: RowHandlers = {
    open,
    longPress,
    points: (p) => setPointsId(p.player.id),
  };

  return (
    <Screen
      title={f ? `${f.home.name} v ${f.away.name}` : 'Fixture'}
      subtitle={f ? `Gameweek ${f.gameweek}` : undefined}
      back={{ label: 'Scores', href: f ? `/scores?gw=${f.gameweek}` : '/scores' }}
      freshness={freshness}
      maxWidth={isWide ? 960 : 640}
    >
      <QueryStatus
        query={fixture}
        loading={
          <View style={{ gap: spacing.md }} testID="fixture-loading">
            <Skeleton height={120} radius={16} />
            <Card flush>
              <SkeletonRows count={8} />
            </Card>
          </View>
        }
      >
        {({ data }) => (
          <View style={{ gap: spacing.lg }} testID="fixture-detail">
            <FixtureHero fixture={data.fixture} mine={mineCount(data)} />
            <BoxScore detail={data} handlers={handlers} wide={isWide} />
            <FixtureBreakdownSheet
              player={pointsFor}
              fixture={data.fixture}
              onClose={() => setPointsId(null)}
            />
          </View>
        )}
      </QueryStatus>
      <RowActionsSheet
        title={menu ? menu.player.player.displayName : null}
        actions={menu ? rowActions(menu.own, menu.player.player.displayName, { canTrade }) : []}
        busy={busy}
        onClose={closeMenu}
        onPick={pick}
      />
      <PlayerSheet
        leagueId={card?.leagueId ?? ''}
        playerId={card?.playerId ?? null}
        onClose={() => setCard(null)}
      />
    </Screen>
  );
}

/** The scoreboard: both clubs, the score (or kickoff), and the clock. */
function FixtureHero({ fixture: f, mine }: { fixture: Schemas['GameweekFixture']; mine: number }) {
  const { colors, spacing } = useTheme();
  const now = useNow(60_000);
  const phase = fixturePhase(f.status);
  const live = phase === 'live';
  const started = live || phase === 'done';
  const winner = winnerOf(f);
  const club = (c: Schemas['ClubRef'], which: 'home' | 'away') => (
    <View style={{ flex: 1, minWidth: 0, alignItems: 'center', gap: spacing.xs }}>
      <ClubCrest code={c.code} size={40} />
      <AppText
        weight={winner === which ? 'bold' : 'semibold'}
        numberOfLines={2}
        style={{ textAlign: 'center' }}
        color={winner !== null && winner !== which ? colors.textMuted : colors.text}
      >
        {c.name}
      </AppText>
    </View>
  );
  const status =
    phase === 'upcoming'
      ? f.kickoffAt
        ? formatDateTime(Date.parse(f.kickoffAt), now)
        : 'Kickoff to be confirmed'
      : phase === 'postponed'
        ? 'Postponed'
        : phase === 'done'
          ? 'Full time'
          : fixtureStatusLabel(f, now);
  return (
    <Card
      testID="fixture-hero"
      accessibilityLabel={fixtureA11yLabel(f, now)}
      style={{
        gap: spacing.md,
        borderColor: live ? colors.accent : colors.border,
        backgroundColor: live ? tint(colors.accent, colors.surface, 0.06) : colors.surface,
      }}
    >
      <View style={{ flexDirection: 'row', alignItems: 'center', gap: spacing.md }}>
        {club(f.home, 'home')}
        <View style={{ alignItems: 'center', gap: spacing.xs, minWidth: 96 }}>
          {started ? (
            <AppText
              variant="display"
              numeric
              testID="fixture-hero-score"
              color={live ? colors.accent : colors.text}
            >
              {`${scoreText(f.homeScore)}–${scoreText(f.awayScore)}`}
            </AppText>
          ) : null}
          {live ? (
            <Pill label={status} tone="live" dot testID="fixture-hero-status" />
          ) : (
            <AppText
              variant="meta"
              muted={phase !== 'postponed'}
              color={phase === 'postponed' ? colors.dangerText : undefined}
              weight="semibold"
              style={{ textAlign: 'center' }}
              testID="fixture-hero-status"
            >
              {status}
            </AppText>
          )}
        </View>
        {club(f.away, 'away')}
      </View>
      {mine > 0 ? (
        <View style={{ flexDirection: 'row', justifyContent: 'center' }}>
          <Pill
            label={mine === 1 ? '1 of your players' : `${mine} of your players`}
            tone="accent"
            testID="fixture-mine-count"
          />
        </View>
      ) : null}
    </Card>
  );
}

/** Both clubs' players: side by side wide, one after the other on phones. */
function BoxScore({
  detail,
  handlers,
  wide,
}: {
  detail: Schemas['FixtureDetail'];
  handlers: RowHandlers;
  wide: boolean;
}) {
  const { spacing } = useTheme();
  const phase = fixturePhase(detail.fixture.status);
  const empty = detail.home.players.length === 0 && detail.away.players.length === 0;
  // Postponed: the notice, then any of my leagues' players it would have had.
  const notice =
    phase === 'postponed' ? (
      <Card>
        <EmptyState
          icon={CalendarX}
          title="Match postponed"
          body="It counts in the gameweek it is replayed: points show up then."
          testID="fixture-postponed"
        />
      </Card>
    ) : empty ? (
      <Card>
        <EmptyState
          icon={Clock}
          title={phase === 'upcoming' ? 'Not kicked off' : 'No players yet'}
          body="Players and their points show up once the match is under way. None of these clubs' players are on your teams."
          testID="fixture-empty"
        />
      </Card>
    ) : null;
  if (empty) return notice;
  return (
    <View style={{ gap: spacing.lg }}>
      {notice}
      <View style={{ flexDirection: wide ? 'row' : 'column', gap: spacing.lg }}>
        {[detail.home, detail.away].map((side, i) => (
          <View key={side.club.code} style={{ flex: wide ? 1 : undefined, gap: spacing.sm }}>
            <SectionHeader
              title={side.club.name}
              detail={i === 0 ? 'Home' : 'Away'}
              testID={`fixture-side-${i === 0 ? 'home' : 'away'}`}
            />
            {side.players.length === 0 ? (
              <Card>
                <AppText muted variant="meta">
                  No players yet.
                </AppText>
              </Card>
            ) : (
              <Card flush>
                {side.players.map((p, j) => (
                  <FixturePlayerRow
                    key={p.player.id}
                    player={p}
                    first={j === 0}
                    onPress={handlers.open(p)}
                    onLongPress={handlers.longPress(p)}
                    onPoints={() => handlers.points(p)}
                  />
                ))}
              </Card>
            )}
          </View>
        ))}
      </View>
    </View>
  );
}

/** On the web a held touch must not select the row's text or open Safari's callout. */
const noTouchSelect: ViewStyle | null =
  Platform.OS === 'web'
    ? ({ userSelect: 'none', WebkitTouchCallout: 'none' } as unknown as ViewStyle)
    : null;

/**
 * One player: position, name, what he did, minutes, the owners' chips
 * and his FPL points. On one of my teams: an accent edge and tint. The
 * row opens his card; a long press (or right click, or the VoiceOver
 * action) its menu; the points are their own button, for the breakdown.
 */
function FixturePlayerRow({
  player: p,
  first,
  onPress,
  onLongPress,
  onPoints,
}: {
  player: Player;
  first: boolean;
  onPress?: () => void;
  onLongPress?: () => void;
  onPoints: () => void;
}) {
  const { colors, spacing } = useTheme();
  const { isWide } = useLayout();
  const badges = ownerBadges(p.owners);
  // Readable chips over all of them: the rest as a count. The row's label
  // reads out every owner, so the count is hidden from screen readers.
  const { shown, more } = ownerChips(badges, isWide ? 4 : 2);
  const mine = badges.some((b) => b.mine);
  const events = matchEvents(p.stats);
  const ownedBy = badges.map((b) => b.a11y).join(', ');
  const label = [
    playerCardLabel(p.player.displayName),
    `${p.points} points`,
    p.minutes > 0 ? `${p.minutes} minutes` : 'not played',
    ...events.map((e) => e.a11y),
    ownedBy ? `owned by ${ownedBy}` : '',
  ]
    .filter(Boolean)
    .join(', ');
  const free = p.owners.length === 0;
  // A right click (web only; RN types lack it): RN Web leaves a touch's
  // context menu to onLongPress (it prevents its default), so only a mouse's reaches here.
  const contextMenu = (
    onLongPress && Platform.OS === 'web'
      ? {
          onContextMenu: (e: { defaultPrevented: boolean; preventDefault: () => void }) => {
            if (e.defaultPrevented) return;
            e.preventDefault();
            onLongPress();
          },
        }
      : {}
  ) as object;
  return (
    <View
      testID={`fx-player-${p.player.id}`}
      style={{
        flexDirection: 'row',
        alignItems: 'stretch',
        borderLeftWidth: 3,
        borderLeftColor: mine ? colors.accent : 'transparent',
        borderTopWidth: first ? 0 : 1,
        borderTopColor: colors.border,
        backgroundColor: mine ? tint(colors.accent, colors.surface, 0.08) : undefined,
      }}
    >
      <Pressable
        testID="fx-player-main"
        accessibilityRole={onPress || onLongPress ? 'button' : undefined}
        accessibilityLabel={label}
        accessibilityActions={
          onLongPress
            ? [{ name: 'longpress', label: free ? 'Show in Players' : 'More actions' }]
            : undefined
        }
        onAccessibilityAction={(e) => {
          if (e.nativeEvent.actionName === 'longpress') onLongPress?.();
        }}
        disabled={!onPress && !onLongPress}
        onPress={onPress}
        onLongPress={onLongPress}
        delayLongPress={LONG_PRESS_MS}
        {...contextMenu}
        style={(state: PressState) => [
          {
            flex: 1,
            minWidth: 0,
            flexDirection: 'row',
            alignItems: 'center',
            gap: spacing.sm,
            paddingVertical: spacing.sm,
            paddingLeft: spacing.lg - 3,
            paddingRight: spacing.xs,
          },
          noTouchSelect,
          ...(onPress || onLongPress ? pressFeedback(colors, state) : []),
        ]}
      >
        <PositionBadge position={p.player.position} size="sm" />
        <View style={{ flex: 1, minWidth: 0, gap: 2 }}>
          <AppText weight={mine ? 'bold' : 'medium'} numberOfLines={1}>
            {p.player.displayName}
          </AppText>
          <View
            style={{
              flexDirection: 'row',
              flexWrap: 'wrap',
              alignItems: 'center',
              gap: spacing.xs,
            }}
          >
            <AppText variant="caption" muted numeric>
              {minutesText(p.minutes)}
            </AppText>
            {events.map((e) => (
              <EventTag key={e.key} event={e} />
            ))}
          </View>
        </View>
        {badges.length > 0 ? (
          <View
            testID="owner-badges"
            style={{
              flexDirection: 'row',
              flexShrink: 1,
              alignItems: 'center',
              justifyContent: 'flex-end',
              gap: 4,
              maxWidth: '45%',
            }}
          >
            {shown.map((b) => (
              <OwnerChip key={b.key} team={b.team} mine={b.mine} a11y={b.a11y} />
            ))}
            {more > 0 ? (
              <AppText
                variant="caption"
                weight="bold"
                muted
                testID="owner-badges-more"
                aria-hidden
                importantForAccessibility="no-hide-descendants"
                style={{ flexShrink: 0 }}
              >
                {`+${more}`}
              </AppText>
            ) : null}
          </View>
        ) : null}
      </Pressable>
      <Pressable
        testID="fx-player-points-button"
        accessibilityRole="button"
        accessibilityLabel={`${p.player.displayName}, ${p.points} points`}
        accessibilityHint="Show points breakdown"
        onPress={onPoints}
        style={(state: PressState) => [
          {
            justifyContent: 'center',
            paddingLeft: spacing.xs,
            paddingRight: spacing.lg,
          },
          ...pressFeedback(colors, state),
        ]}
      >
        <AppText
          numeric
          weight="bold"
          testID="fx-player-points"
          style={{ minWidth: 28, textAlign: 'right' }}
          color={mine ? colors.accent : colors.text}
        >
          {String(p.points)}
        </AppText>
      </Pressable>
    </View>
  );
}

function EventTag({ event: e }: { event: MatchEvent }) {
  const { colors, radii } = useTheme();
  const fg = e.tone === 'good' ? colors.win : e.tone === 'bad' ? colors.loss : colors.textMuted;
  return (
    <View
      testID={`event-${e.key}`}
      style={{
        paddingHorizontal: 4,
        borderRadius: radii.sm,
        backgroundColor: tint(fg, colors.surface),
      }}
    >
      <AppText variant="caption" weight="semibold" numeric color={fg}>
        {e.label}
      </AppText>
    </View>
  );
}
