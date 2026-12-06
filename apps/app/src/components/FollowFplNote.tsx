import { View } from 'react-native';

import { AppText } from './AppText';
import { RefreshCw } from './icons';
import { FOLLOW_FPL_NOTE } from '@/lib/follow-fpl';
import { tint, useTheme } from '@/theme';

/**
 * Where a move would be made in a league that follows FPL Draft (ADR
 * 0018): one compact line saying moves are made there. The move controls
 * around it are hidden; everything stays viewable.
 */
export function FollowFplNote({
  text = FOLLOW_FPL_NOTE,
  testID = 'follow-fpl-note',
}: {
  text?: string;
  testID?: string;
}) {
  const { colors, spacing, radii } = useTheme();
  return (
    <View
      role="note"
      testID={testID}
      style={{
        flexDirection: 'row',
        alignItems: 'center',
        gap: spacing.sm,
        paddingHorizontal: spacing.md,
        paddingVertical: spacing.sm,
        borderRadius: radii.md,
        borderWidth: 1,
        borderColor: tint(colors.accent, colors.background, 0.4),
        backgroundColor: tint(colors.accent, colors.background, 0.1),
      }}
    >
      <RefreshCw size={16} color={colors.accent} strokeWidth={2.4} aria-hidden />
      <AppText variant="meta" style={{ flex: 1 }}>
        {text}
      </AppText>
    </View>
  );
}
