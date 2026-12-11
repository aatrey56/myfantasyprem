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

export interface XgSummary {
  xg: number;
  xa: number;
  xgi: number;
  /** Expected goals conceded; null when no gameweek sent it. */
  xgc: number | null;
  goals: number;
  minutes: number;
  /** Per 90 minutes; null before any minutes. */
  xgPer90: number | null;
  xaPer90: number | null;
  /** Goals scored minus xG: above 0 is finishing above expectation. */
  goalsMinusXg: number;
}

/**
 * Season xG from the played gameweeks (FPL's per-match expected stats,
 * from Opta). Null when no gameweek sent expected goals.
 */
export function xgSummary(gameweeks: Detail['gameweeks']): XgSummary | null {
  const tracked = gameweeks.filter((g) => g.stats.expectedGoals !== null);
  if (tracked.length === 0) return null;
  const sum = (pick: (g: Detail['gameweeks'][number]) => number | null | undefined) =>
    tracked.reduce((s, g) => s + (pick(g) ?? 0), 0);
  const xg = sum((g) => g.stats.expectedGoals);
  const xa = sum((g) => g.stats.expectedAssists);
  const hasXgi = tracked.some((g) => g.stats.expectedGoalInvolvements !== null);
  const minutes = sum((g) => g.minutes);
  const goals = sum((g) => g.stats.goalsScored);
  return {
    xg,
    xa,
    xgi: hasXgi ? sum((g) => g.stats.expectedGoalInvolvements) : xg + xa,
    xgc: tracked.some((g) => g.stats.expectedGoalsConceded !== null)
      ? sum((g) => g.stats.expectedGoalsConceded)
      : null,
    goals,
    minutes,
    xgPer90: minutes > 0 ? (xg / minutes) * 90 : null,
    xaPer90: minutes > 0 ? (xa / minutes) * 90 : null,
    goalsMinusXg: goals - xg,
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
    { key: 'gxg', label: 'G−xG', value: signedTwo(x.goalsMinusXg) },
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
