import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react-native';
import type { ReactNode } from 'react';
import { SafeAreaProvider } from 'react-native-safe-area-context';

import { FollowFplSetting } from './FollowFplSetting';

jest.mock('@/api/config', () => ({ API_BASE_URL: 'http://api.test' }));

const LEAGUE = 'lg_01k7m2xq800000000000000001';
const patches: unknown[] = [];

const realFetch = globalThis.fetch;
beforeAll(() => {
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = new Request(input, init);
    const { pathname } = new URL(request.url);
    if (request.method !== 'PATCH' || pathname !== `/v1/leagues/${LEAGUE}`)
      throw new Error(`unexpected ${request.method} ${pathname}`);
    patches.push(await request.json());
    const now = new Date().toISOString();
    // The screen reads the league again afterwards; the body itself is not used.
    return new Response(
      JSON.stringify({ data: {}, meta: { dataAsOf: now, serverTime: now, stale: false } }),
      { status: 200, headers: { 'content-type': 'application/json' } },
    );
  }) as typeof fetch;
});
afterAll(() => {
  globalThis.fetch = realFetch;
});
beforeEach(() => {
  patches.length = 0;
});

function renderSetting(props: { following: boolean; isCommissioner: boolean }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <SafeAreaProvider
      initialMetrics={{
        frame: { x: 0, y: 0, width: 375, height: 812 },
        insets: { top: 0, left: 0, right: 0, bottom: 0 },
      }}
    >
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    </SafeAreaProvider>
  );
  return render(<FollowFplSetting leagueId={LEAGUE} {...props} />, { wrapper });
}

describe('FollowFplSetting', () => {
  it('shows members the mode, with no switch', async () => {
    await renderSetting({ following: true, isCommissioner: false });
    expect(screen.queryByTestId('follow-fpl-switch')).toBeNull();
    expect(screen.getByTestId('follow-fpl-value')).toHaveTextContent('On');
    expect(screen.getByTestId('follow-fpl-mode')).toHaveTextContent(
      'Lineups, waivers and free agents are made in FPL Draft and sync here automatically. Trades are made here.',
    );
  });

  it('asks the commissioner before turning following off, and sends nothing on cancel', async () => {
    await renderSetting({ following: true, isCommissioner: true });
    await fireEvent(screen.getByTestId('follow-fpl-switch'), 'valueChange', false);
    const dialog = screen.getByTestId('follow-fpl-confirm');
    expect(dialog).toHaveTextContent(
      /Stop following FPL Draft\?Moves will be made here from now on and automatic syncs stop\. You can still re-sync by hand\./,
    );
    await fireEvent.press(within(dialog).getByTestId('confirm-cancel'));
    expect(screen.queryByTestId('follow-fpl-confirm')).toBeNull();
    expect(patches).toEqual([]);
  });

  it('turns following off once confirmed', async () => {
    await renderSetting({ following: true, isCommissioner: true });
    await fireEvent(screen.getByTestId('follow-fpl-switch'), 'valueChange', false);
    await fireEvent.press(
      within(screen.getByTestId('follow-fpl-confirm')).getByTestId('confirm-ok'),
    );
    await waitFor(() => expect(patches).toEqual([{ settings: { followFpl: false } }]));
  });

  it('warns that following again replaces the moves made here', async () => {
    await renderSetting({ following: false, isCommissioner: true });
    expect(screen.getByTestId('follow-fpl-mode')).toHaveTextContent(
      'Moves are made here. Nothing syncs by itself.',
    );
    await fireEvent(screen.getByTestId('follow-fpl-switch'), 'valueChange', true);
    expect(screen.getByTestId('follow-fpl-confirm')).toHaveTextContent(
      /Lineups, waivers and free agents will be made in FPL Draft again\. The next sync replaces every move made here since the last one\./,
    );
    await fireEvent.press(
      within(screen.getByTestId('follow-fpl-confirm')).getByTestId('confirm-ok'),
    );
    await waitFor(() => expect(patches).toEqual([{ settings: { followFpl: true } }]));
  });
});
