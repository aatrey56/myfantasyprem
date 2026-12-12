import { render, screen } from '@testing-library/react-native';
import type { ReactNode } from 'react';
import { SafeAreaProvider } from 'react-native-safe-area-context';

import { StaleBanner } from './StaleBanner';

const wrap = (children: ReactNode) => (
  <SafeAreaProvider
    initialMetrics={{
      frame: { x: 0, y: 0, width: 393, height: 852 },
      insets: { top: 0, left: 0, right: 0, bottom: 0 },
    }}
  >
    {children}
  </SafeAreaProvider>
);

describe('StaleBanner', () => {
  it('renders nothing for an epoch-0 timestamp', async () => {
    await render(wrap(<StaleBanner freshness={{ kind: 'upstreamStale', since: 0 }} />));
    expect(screen.queryByTestId('stale-banner')).toBeNull();
  });

  it('renders a real timestamp', async () => {
    await render(
      wrap(<StaleBanner freshness={{ kind: 'upstreamStale', since: Date.now() - 3_600_000 }} />),
    );
    expect(screen.getByTestId('stale-banner')).toBeTruthy();
  });
});

describe('StaleBanner server failures', () => {
  it('tells a server error from an unreachable server', async () => {
    const at = Date.now() - 60_000;
    await render(wrap(<StaleBanner freshness={{ kind: 'serverError', lastUpdatedAt: at }} />));
    expect(screen.getByTestId('server-error-banner')).toHaveTextContent(
      /^Something went wrong on our side, retrying · showing data from/,
    );
    expect(screen.queryByTestId('unreachable-banner')).toBeNull();
  });
});
