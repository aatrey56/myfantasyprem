import { fireEvent, render, screen } from '@testing-library/react-native';
import { Text } from 'react-native';

import { QueryStatus, type QueryLike } from './QueryStatus';

const envelope = { data: {}, meta: { serverTime: '', dataAsOf: '' } } as never;

function query(over: Partial<QueryLike<never>> = {}): QueryLike<never> {
  return {
    data: envelope,
    error: null,
    isPending: false,
    isError: false,
    isLoadingError: false,
    isRefetchError: false,
    dataUpdatedAt: Date.parse('2026-12-11T12:00:00Z'),
    errorUpdatedAt: 0,
    refetch: jest.fn(),
    ...over,
  };
}

describe('QueryStatus refresh strip', () => {
  it('shows one strip for nested failed refetches, and Retry refetches both', async () => {
    const outer = query({ isRefetchError: true, isError: true });
    const inner = query({ isRefetchError: true, isError: true });
    await render(
      <QueryStatus query={outer}>
        {() => <QueryStatus query={inner}>{() => <Text>body</Text>}</QueryStatus>}
      </QueryStatus>,
    );
    expect(screen.getAllByTestId('refresh-error')).toHaveLength(1);
    expect(screen.getByText('body')).toBeOnTheScreen();
    await fireEvent.press(screen.getByTestId('refresh-retry'));
    expect(outer.refetch).toHaveBeenCalledTimes(1);
    expect(inner.refetch).toHaveBeenCalledTimes(1);
  });

  it('lifts a nested failure to the top when the outer query is fine', async () => {
    const inner = query({ isRefetchError: true, isError: true });
    await render(
      <QueryStatus query={query()}>
        {() => <QueryStatus query={inner}>{() => <Text>body</Text>}</QueryStatus>}
      </QueryStatus>,
    );
    expect(screen.getAllByTestId('refresh-error')).toHaveLength(1);
    await fireEvent.press(screen.getByTestId('refresh-retry'));
    expect(inner.refetch).toHaveBeenCalledTimes(1);
  });

  it('shows no strip when nothing failed', async () => {
    await render(<QueryStatus query={query()}>{() => <Text>body</Text>}</QueryStatus>);
    expect(screen.queryByTestId('refresh-error')).toBeNull();
  });
});
