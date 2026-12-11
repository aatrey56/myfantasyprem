import type { Schemas } from '@myfantasyprem/api-client';
import { View } from 'react-native';

import { AppText } from '../AppText';
import { MISSING } from '@/lib/gamelog';
import { useTheme } from '@/theme';

type Detail = Schemas['PlayerDetail'];
type SetPieces = Schemas['PlayerSetPieces'];

/** 1 -> "1st", 2 -> "2nd", 11 -> "11th", 22 -> "22nd". */
export function ordinal(n: number): string {
  const tens = n % 100;
  if (tens >= 11 && tens <= 13) return `${n}th`;
  switch (n % 10) {
    case 1:
      return `${n}st`;
    case 2:
      return `${n}nd`;
    case 3:
      return `${n}rd`;
    default:
      return `${n}th`;
  }
}

/** The set-piece lists in card order; null when the player is on none. */
export function setPieceItems(
  sp: SetPieces | null | undefined,
): { label: string; value: string }[] | null {
  if (!sp) return null;
  const items = [
    { label: 'Penalties', order: sp.penalties },
    { label: 'Corners', order: sp.cornersAndIndirectFreekicks },
    { label: 'Direct FKs', order: sp.directFreekicks },
  ];
  if (items.every((i) => i.order === null || i.order === undefined)) return null;
  return items.map((i) => ({
    label: i.label,
    value: i.order === null || i.order === undefined ? MISSING : ordinal(i.order),
  }));
}

/** Each stat is null when no gameweek sent it (shown as a dash, never 0). */
export interface XgSummary {
  xg: number | null;
  xa: number | null;
  /** Per gameweek FPL's xGI, else xG + xA when the week sent both. */
  xgi: number | null;
  /** Expected goals conceded. */
  xgc: number | null;
  /** Goals and minutes in the gameweeks that sent xG. */
  goals: number;
  minutes: number;
  /** Per 90 minutes of the gameweeks that sent the stat; null before any. */
  xgPer90: number | null;
  xaPer90: number | null;
  /** Goals scored minus xG, over the same gameweeks: above 0 is finishing above expectation. */
  goalsMinusXg: number | null;
}

type Week = Detail['gameweeks'][number];
type StatOf = (g: Week) => number | null | undefined;

/** The total of pick over the gameweeks that sent it, and their minutes. */
function tally(gameweeks: Detail['gameweeks'], pick: StatOf) {
  let total = 0;
  let minutes = 0;
  let goals = 0;
  let weeks = 0;
  for (const g of gameweeks) {
    const v = pick(g);
    if (v === null || v === undefined) continue;
    total += v;
    minutes += g.minutes;
    goals += g.stats.goalsScored ?? 0;
    weeks++;
  }
  return weeks > 0 ? { total, minutes, goals } : null;
}

const per90 = (t: { total: number; minutes: number } | null) =>
  t && t.minutes > 0 ? (t.total / t.minutes) * 90 : null;

const weekXgi: StatOf = (g) => {
  const { expectedGoalInvolvements: xgi, expectedGoals: xg, expectedAssists: xa } = g.stats;
  if (xgi !== null && xgi !== undefined) return xgi;
  return xg !== null && xg !== undefined && xa !== null && xa !== undefined ? xg + xa : null;
};

/**
 * Season xG from the played gameweeks (FPL's per-match expected stats,
 * from Opta). Each stat counts only the gameweeks that sent it. Null when
 * no gameweek sent any expected stat.
 */
export function xgSummary(gameweeks: Detail['gameweeks']): XgSummary | null {
  const xg = tally(gameweeks, (g) => g.stats.expectedGoals);
  const xa = tally(gameweeks, (g) => g.stats.expectedAssists);
  const xgi = tally(gameweeks, weekXgi);
  const xgc = tally(gameweeks, (g) => g.stats.expectedGoalsConceded);
  if (!xg && !xa && !xgi && !xgc) return null;
  return {
    xg: xg?.total ?? null,
    xa: xa?.total ?? null,
    xgi: xgi?.total ?? null,
    xgc: xgc?.total ?? null,
    goals: xg?.goals ?? 0,
    minutes: xg?.minutes ?? 0,
    xgPer90: per90(xg),
    xaPer90: per90(xa),
    goalsMinusXg: xg ? xg.goals - xg.total : null,
  };
}

const two = (n: number | null) => (n === null ? MISSING : n.toFixed(2));

/** "+0.58", "−1.20", "0.00". */
export function signedTwo(n: number): string {
  const s = Math.abs(n).toFixed(2);
  if (s === '0.00') return s;
  return n > 0 ? `+${s}` : `−${s}`;
}

/** The xG tiles in card order; xGC for goalkeepers and defenders only. */
export function xgTiles(
  x: XgSummary,
  position: Schemas['Position'],
): { key: string; label: string; value: string }[] {
  const defensive = position === 'GKP' || position === 'DEF';
  return [
    { key: 'xg', label: 'xG', value: two(x.xg) },
    { key: 'xa', label: 'xA', value: two(x.xa) },
    { key: 'xgi', label: 'xGI', value: two(x.xgi) },
    ...(defensive ? [{ key: 'xgc', label: 'xGC', value: two(x.xgc) }] : []),
    { key: 'xg90', label: 'xG/90', value: two(x.xgPer90) },
    { key: 'xa90', label: 'xA/90', value: two(x.xaPer90) },
    {
      key: 'gxg',
      label: 'G−xG',
      value: x.goalsMinusXg === null ? MISSING : signedTwo(x.goalsMinusXg),
    },
  ];
}

/**
 * Set-piece duties and the season's xG, above the season table. Each part
 * is left out when there is nothing to show, and the block with both.
 */
export function SetPiecesXg({
  d,
}: {
  d: Pick<Detail, 'gameweeks' | 'player'> & Partial<Pick<Detail, 'setPieces'>>;
}) {
  const { colors, spacing, radii } = useTheme();
  const pieces = setPieceItems(d.setPieces);
  const xg = xgSummary(d.gameweeks);
  if (!pieces && !xg) return null;
  const caps = { fontSize: 11, lineHeight: 14, letterSpacing: 0.8 } as const;
  return (
    <View testID="card-extras" style={{ gap: spacing.sm }}>
      {pieces ? (
        <View
          testID="card-setpieces"
          accessible
          accessibilityLabel={`Set pieces: ${pieces.map((p) => `${p.label} ${p.value}`).join(', ')}`}
          style={{
            flexDirection: 'row',
            flexWrap: 'wrap',
            alignItems: 'baseline',
            gap: spacing.sm,
          }}
        >
          <AppText variant="eyebrow" muted numberOfLines={1} style={caps}>
            Set pieces
          </AppText>
          <AppText variant="meta">{pieces.map((p) => `${p.label} ${p.value}`).join(' · ')}</AppText>
        </View>
      ) : null}
      {xg ? (
        <View testID="card-xg" style={{ gap: spacing.xs }}>
          <View style={{ flexDirection: 'row', alignItems: 'baseline', gap: spacing.sm }}>
            {/* xG keeps its lower-case x. */}
            <AppText
              variant="eyebrow"
              muted
              numberOfLines={1}
              style={[caps, { textTransform: 'none' }]}
            >
              xG
            </AppText>
            <AppText variant="meta" subtle>
              FPL/Opta
            </AppText>
          </View>
          <View style={{ flexDirection: 'row', flexWrap: 'wrap', gap: spacing.xs }}>
            {xgTiles(xg, d.player.position).map((t) => (
              <View
                key={t.key}
                testID={`xg-tile-${t.key}`}
                accessible
                accessibilityLabel={`${t.label}: ${t.value}`}
                style={{
                  flexDirection: 'row',
                  alignItems: 'baseline',
                  gap: spacing.xs,
                  paddingHorizontal: spacing.sm,
                  paddingVertical: spacing.xs,
                  borderRadius: radii.md,
                  borderWidth: 1,
                  borderColor: colors.border,
                }}
              >
                <AppText variant="meta" muted>
                  {t.label}
                </AppText>
                <AppText variant="meta" numeric weight="semibold">
                  {t.value}
                </AppText>
              </View>
            ))}
          </View>
        </View>
      ) : null}
    </View>
  );
}
