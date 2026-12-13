import { View } from 'react-native';

import { AppText } from '../AppText';
import { Card } from '../Card';
import { RefreshCw } from '../icons';
import { useNow } from '@/api/freshness';
import { useLeagueSync } from '@/api/sync-hooks';
import { FOLLOW_FPL_NOTE, followSyncLines } from '@/lib/follow-fpl';
import { useTheme } from '@/theme';

/**
 * Status for a league that follows FPL Draft (ADR 0018, 0019): what its
 * syncs do to moves made here, when the league last matched FPL Draft and
 * when the next automatic sync is due. The commissioner also sees automatic syncs failing in a row.
 * Nothing for a league played here: its FPL status stays in settings.
 */
export function FollowSyncCard({
  leagueId,
  isCommissioner,
}: {
  leagueId: string;
  isCommissioner: boolean;
}) {
  const { colors, spacing } = useTheme();
  const now = useNow(30_000);
  const sync = useLeagueSync(leagueId);
  const data = sync.data?.data;
  const lines = data ? followSyncLines(data, isCommissioner, now) : null;
  return (
    <Card testID="follow-fpl-status" style={{ gap: spacing.xs }}>
      <View style={{ flexDirection: 'row', alignItems: 'center', gap: spacing.sm }}>
        <RefreshCw size={16} color={colors.accent} strokeWidth={2.4} aria-hidden />
        <AppText weight="semibold" style={{ flex: 1 }} testID="fpl-last-synced">
          {lines?.last ?? 'Follows FPL Draft'}
        </AppText>
      </View>
      {lines?.next ? (
        <AppText variant="meta" muted testID="fpl-next-sync" accessibilityLabel={lines.next.label}>
          {lines.next.text}
        </AppText>
      ) : null}
      <AppText variant="meta" muted>
        {FOLLOW_FPL_NOTE}
      </AppText>
      {lines?.failure ? (
        <AppText variant="meta" color={colors.loss} role="alert" testID="fpl-sync-failure">
          {lines.failure}
        </AppText>
      ) : null}
    </Card>
  );
}
