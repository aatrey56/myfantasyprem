import { useState } from 'react';
import { Switch, View } from 'react-native';

import { AppText } from '../AppText';
import { Card } from '../Card';
import { Pill } from '../Chip';
import { ConfirmDialog } from '../Sheet';
import { useToast } from '../Toast';
import { useUpdateLeague } from '@/api/league-admin-hooks';
import { describeError } from '@/lib/errors';
import { followConfirm } from '@/lib/follow-fpl';
import { useTheme } from '@/theme';

/**
 * Whether an imported league follows FPL Draft (ADR 0018). The
 * commissioner switches it, after a confirmation (logged as a commissioner
 * move); members see the mode.
 */
export function FollowFplSetting({
  leagueId,
  following,
  isCommissioner,
}: {
  leagueId: string;
  following: boolean;
  isCommissioner: boolean;
}) {
  const { colors, spacing } = useTheme();
  const toast = useToast();
  const update = useUpdateLeague(leagueId);
  // The value the commissioner asked for, waiting for the confirmation.
  const [asked, setAsked] = useState<boolean | null>(null);
  const copy = asked === null ? null : followConfirm(asked);
  return (
    <Card testID="follow-fpl-setting">
      <View style={{ flexDirection: 'row', alignItems: 'center', gap: spacing.md }}>
        <View style={{ flex: 1, gap: 2 }}>
          <AppText weight="semibold" nativeID="follow-fpl-label">
            Follow FPL Draft
          </AppText>
          <AppText variant="meta" muted testID="follow-fpl-mode">
            {following
              ? 'Played here and synced from FPL Draft automatically: each sync makes rosters match FPL Draft, undoing moves made only here.'
              : 'Played here only. Nothing syncs by itself.'}
          </AppText>
        </View>
        {isCommissioner ? (
          <Switch
            value={following}
            disabled={update.isPending}
            onValueChange={setAsked}
            accessibilityLabel="Follow FPL Draft"
            aria-labelledby="follow-fpl-label"
            testID="follow-fpl-switch"
            trackColor={{ true: colors.accent, false: colors.surfaceRaised }}
            thumbColor={colors.text}
            {...({ activeThumbColor: colors.onAccent } as object)}
          />
        ) : (
          <Pill
            label={following ? 'On' : 'Off'}
            tone={following ? 'accent' : 'neutral'}
            testID="follow-fpl-value"
          />
        )}
      </View>
      <ConfirmDialog
        visible={copy !== null}
        title={copy?.title ?? ''}
        message={copy?.message ?? ''}
        confirmLabel={copy?.confirm ?? 'OK'}
        // Following again: the next sync undoes moves made only here.
        destructive={asked === true}
        loading={update.isPending}
        onCancel={() => setAsked(null)}
        onConfirm={() => {
          if (asked === null) return;
          update.mutate(
            { settings: { followFpl: asked } },
            {
              onSuccess: () =>
                toast({
                  message: asked ? 'Following FPL Draft' : 'Stopped following FPL Draft',
                  tone: 'success',
                }),
              onError: (e) => toast({ message: describeError(e), tone: 'error' }),
              onSettled: () => setAsked(null),
            },
          );
        }}
        testID="follow-fpl-confirm"
      />
    </Card>
  );
}
