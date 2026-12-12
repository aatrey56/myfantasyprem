import { useId, useState } from 'react';
import { Platform, Pressable, View, type TextInputProps } from 'react-native';

import { AppText, INPUT_MAX_FONT_SCALE } from './AppText';
import { Minus, Plus } from './icons';
import { pressFeedback, type PressState } from './pressable';
import { useSheetTextInput } from './sheet-input';
import { charCounter, nameLength } from '@/lib/names';
import { useTheme } from '@/theme';

interface Props extends Omit<TextInputProps, 'style'> {
  label: string;
  /** Shown under the field in red, and announced. */
  error?: string | null;
  hint?: string;
  testID?: string;
  /** Shows "28/32" under the field once the value nears `maxLength`. */
  counter?: boolean;
}

/** A labelled text input with hint and error text. */
export function TextField({
  label,
  error,
  hint,
  testID,
  counter,
  onFocus,
  onBlur,
  ...rest
}: Props) {
  const { colors, spacing, radii, fontSizes, layout } = useTheme();
  const [focused, setFocused] = useState(false);
  // Inside a native sheet: its own input, so the sheet rises above the keyboard.
  const renderInput = useSheetTextInput();
  const id = useId();
  // A multiline input is a <textarea> on web and a text view on iOS: neither
  // centres its text vertically, so give it an explicit line height and equal
  // top/bottom padding that centres one line in the minimum height.
  const lineHeight = Math.round(fontSizes.md * 1.35);
  const multilinePadding = rest.multiline
    ? {
        lineHeight,
        paddingVertical: Math.max(spacing.sm, (layout.touch - 2 - lineHeight) / 2),
        textAlignVertical: 'top' as const,
        // Web: one row that grows with the text (browsers without
        // field-sizing keep one scrolling row, still centred).
        ...({ fieldSizing: 'content' } as object),
      }
    : null;
  const count =
    counter && rest.maxLength !== undefined ? charCounter(rest.value ?? '', rest.maxLength) : null;
  return (
    <View style={{ gap: spacing.xs }}>
      <AppText variant="meta" weight="semibold" nativeID={`${id}-label`}>
        {label}
      </AppText>
      {renderInput({
        maxFontSizeMultiplier: INPUT_MAX_FONT_SCALE,
        // Web only: one starting row for the textarea. On iOS and Android
        // numberOfLines caps the height, so the field would stop growing.
        ...(rest.multiline && Platform.OS === 'web' ? { numberOfLines: 1 } : null),
        ...rest,
        testID: testID,
        accessibilityLabel: label,
        'aria-labelledby': `${id}-label`,
        ...({
          'aria-invalid': Boolean(error),
          'aria-describedby': error ? `${id}-error` : hint ? `${id}-hint` : undefined,
        } as object),
        placeholderTextColor: colors.textSubtle,
        onFocus: (e) => {
          setFocused(true);
          onFocus?.(e);
        },
        onBlur: (e) => {
          setFocused(false);
          onBlur?.(e);
        },
        style: {
          minHeight: layout.touch,
          paddingHorizontal: spacing.md,
          borderRadius: radii.md,
          borderWidth: 1,
          borderColor: error ? colors.loss : focused ? colors.accent : colors.border,
          backgroundColor: colors.background,
          color: colors.text,
          fontSize: fontSizes.md,
          ...multilinePadding,
          // The border colour is the focus indicator; drop the browser outline.
          ...({ outlineStyle: 'none' } as object),
        },
      })}
      <View style={{ flexDirection: 'row', gap: spacing.sm }}>
        <View style={{ flex: 1 }}>
          {error ? (
            <AppText variant="meta" color={colors.loss} nativeID={`${id}-error`} role="alert">
              {error}
            </AppText>
          ) : hint ? (
            <AppText variant="meta" muted nativeID={`${id}-hint`}>
              {hint}
            </AppText>
          ) : null}
        </View>
        {count ? (
          <AppText
            variant="meta"
            numeric
            color={
              nameLength(rest.value ?? '') >= (rest.maxLength ?? 0)
                ? colors.warning
                : colors.textMuted
            }
            aria-live="polite"
            accessibilityLabel={`${count.replace('/', ' of ')} characters`}
            testID={testID ? `${testID}-count` : undefined}
          >
            {count}
          </AppText>
        ) : null}
      </View>
    </View>
  );
}

interface StepperProps {
  label: string;
  value: number;
  min: number;
  max: number;
  onChange: (value: number) => void;
  /** Formats the value, e.g. "10 teams". */
  format?: (value: number) => string;
  testID?: string;
}

/** − value + with keyboard-reachable buttons, for small integer settings. */
export function Stepper({ label, value, min, max, onChange, format, testID }: StepperProps) {
  const { colors, spacing, radii, layout } = useTheme();
  const button = (delta: number) => {
    const next = value + delta;
    const disabled = next < min || next > max;
    const Icon = delta < 0 ? Minus : Plus;
    return (
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={`${delta < 0 ? 'Fewer' : 'More'} ${label.toLowerCase()}`}
        accessibilityState={{ disabled }}
        disabled={disabled}
        onPress={() => onChange(next)}
        testID={testID ? `${testID}-${delta < 0 ? 'minus' : 'plus'}` : undefined}
        style={(state: PressState) => [
          {
            width: layout.touch,
            height: layout.touch,
            alignItems: 'center',
            justifyContent: 'center',
            borderRadius: radii.md,
            borderWidth: 1,
            borderColor: colors.border,
          },
          ...pressFeedback(colors, state, { disabled }),
        ]}
      >
        <Icon size={18} color={colors.text} />
      </Pressable>
    );
  };
  return (
    <View style={{ gap: spacing.xs }}>
      <AppText variant="meta" weight="semibold">
        {label}
      </AppText>
      <View
        accessibilityRole="adjustable"
        accessibilityValue={{ min, max, now: value, text: format ? format(value) : String(value) }}
        style={{ flexDirection: 'row', alignItems: 'center', gap: spacing.md }}
      >
        {button(-1)}
        <AppText
          variant="heading"
          numeric
          testID={testID ? `${testID}-value` : undefined}
          style={{ minWidth: 88, textAlign: 'center' }}
        >
          {format ? format(value) : String(value)}
        </AppText>
        {button(1)}
      </View>
    </View>
  );
}
