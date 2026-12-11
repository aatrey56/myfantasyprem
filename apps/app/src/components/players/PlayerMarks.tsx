import { View } from 'react-native';

import { AppText } from '../AppText';
import { tint, useTheme } from '@/theme';

/**
 * A row's personal marks after the name: a small BLOCK chip when the player
 * is on his team's trade block.
 */
export function PlayerMarks({ onBlock }: { onBlock?: boolean }) {
  const { colors, radii } = useTheme();
  if (!onBlock) return null;
  return (
    <View style={{ flexDirection: 'row', alignItems: 'center', gap: 4 }}>
      {onBlock ? (
        <View
          testID="row-block"
          accessibilityLabel="On the trade block"
          style={{
            paddingHorizontal: 4,
            borderRadius: radii.sm,
            backgroundColor: tint(colors.accent, colors.surface),
          }}
        >
          <AppText
            weight="bold"
            color={colors.accentBright}
            style={{ fontSize: 10, lineHeight: 14, letterSpacing: 0.6 }}
          >
            BLOCK
          </AppText>
        </View>
      ) : null}
    </View>
  );
}

/** Spoken marks for a row's label. */
export function marksA11y(onBlock?: boolean): string {
  return onBlock ? 'on the trade block' : '';
}
