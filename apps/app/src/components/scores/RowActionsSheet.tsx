import { ActivityIndicator, View } from 'react-native';

import { ArrowLeftRight, Swords, type LucideIcon } from '../icons';
import { ListRow } from '../ListRow';
import { Sheet } from '../Sheet';
import type { RowAction, RowActionKey } from '@/lib/fixture-row-actions';
import { useTheme } from '@/theme';

const ICONS: Record<RowActionKey, LucideIcon> = {
  'my-matchup': Swords,
  matchup: Swords,
  trade: ArrowLeftRight,
};

interface Props {
  /** The player's name: the dialog's title. Null: closed. */
  title: string | null;
  actions: readonly RowAction[];
  /** The action waiting on a fetch: it spins (the screen ignores picks meanwhile). */
  busy?: RowActionKey | null;
  onClose: () => void;
  onPick: (key: RowActionKey) => void;
}

/** A box-score row's long-press menu: a small centred pop-up of actions. */
export function RowActionsSheet({ title, actions, busy = null, onClose, onPick }: Props) {
  const { colors, radii } = useTheme();
  return (
    <Sheet
      visible={title !== null}
      onClose={onClose}
      title={title ?? 'Player'}
      testID="row-actions"
      presentation="center"
      wideWidth={380}
    >
      <View
        style={{
          borderWidth: 1,
          borderColor: colors.border,
          borderRadius: radii.md,
          overflow: 'hidden',
        }}
      >
        {actions.map((a, i) => {
          const Icon = ICONS[a.key];
          return (
            <ListRow
              key={a.key}
              divider={i > 0}
              left={<Icon size={20} color={colors.accentBright} aria-hidden />}
              title={a.label}
              accessibilityLabel={a.label}
              accessibilityHint={a.hint}
              chevron={busy !== a.key}
              right={
                busy === a.key ? (
                  <ActivityIndicator
                    size="small"
                    color={colors.accentBright}
                    testID="row-action-busy"
                  />
                ) : undefined
              }
              onPress={() => onPick(a.key)}
              testID={`row-action-${a.key}`}
            />
          );
        })}
      </View>
    </Sheet>
  );
}
