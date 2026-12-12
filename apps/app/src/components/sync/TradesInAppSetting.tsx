import { Switch, View } from 'react-native';

import { AppText } from '../AppText';
import { Card } from '../Card';
import { Pill } from '../Chip';
import { useToast } from '../Toast';
import { useUpdateLeague } from '@/api/league-admin-hooks';
import { describeError } from '@/lib/errors';
import { TRADES_IN_APP_LABEL, TRADES_IN_APP_NOTE } from '@/lib/follow-fpl';
import { useTheme } from '@/theme';

/**
 * The in-app trades trial of a league that follows FPL Draft (ADR 0019):
 * the commissioner switches it (a commissioner move); members see it.
 * Shown only while the league follows FPL Draft.
 */
export function TradesInAppSetting({
  leagueId,
  on,
  isCommissioner,
}: {
  leagueId: string;
  on: boolean;
  isCommissioner: boolean;
}) {
  const { colors, spacing } = useTheme();
  const toast = useToast();
  const update = useUpdateLeague(leagueId);
  return (
    <Card testID="trades-in-app-setting">
      <View style={{ flexDirection: 'row', alignItems: 'center', gap: spacing.md }}>
        <View style={{ flex: 1, gap: 2 }}>
          <AppText weight="semibold" nativeID="trades-in-app-label">
            {TRADES_IN_APP_LABEL}
          </AppText>
          <AppText variant="meta" muted testID="trades-in-app-note">
            {TRADES_IN_APP_NOTE}
          </AppText>
        </View>
        {isCommissioner ? (
          <Switch
            value={on}
            disabled={update.isPending}
            onValueChange={(next) =>
              update.mutate(
                { settings: { tradesInApp: next } },
                {
                  onSuccess: () =>
                    toast({
                      message: next ? 'Trades in the app on' : 'Trades in the app off',
                      tone: 'success',
                    }),
                  onError: (e) => toast({ message: describeError(e), tone: 'error' }),
                },
              )
            }
            accessibilityLabel={TRADES_IN_APP_LABEL}
            aria-labelledby="trades-in-app-label"
            testID="trades-in-app-switch"
            trackColor={{ true: colors.accent, false: colors.surfaceRaised }}
            thumbColor={colors.text}
            {...({ activeThumbColor: colors.onAccent } as object)}
          />
        ) : (
          <Pill
            label={on ? 'On' : 'Off'}
            tone={on ? 'accent' : 'neutral'}
            testID="trades-in-app-value"
          />
        )}
      </View>
    </Card>
  );
}
