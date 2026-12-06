import { ApiError } from '@myfantasyprem/api-client';

import { createQueryClient } from './query-client';

const problem = (slug: string) => ({
  type: `https://myfantasyprem.example/problems/${slug}`,
  title: 'Made in FPL Draft',
  status: 409,
  detail: 'This league follows FPL Draft: make this move in FPL Draft.',
});

/** Runs a mutation that fails with `error` and reports which queries went stale. */
async function staleAfter(error: unknown) {
  const client = createQueryClient();
  const keys = [
    ['league', 'lg_a'],
    ['league', 'lg_b'],
    ['league', 'lg_a', 'players', {}],
    ['me', 'leagues'],
  ];
  for (const key of keys) client.setQueryData(key, { data: 1 });
  await client
    .getMutationCache()
    .build(client, {
      mutationFn: () => Promise.reject(error),
    })
    .execute(undefined)
    .catch(() => undefined);
  const stale = keys.filter((k) => client.getQueryState(k)?.isInvalidated).map((k) => k.join('/'));
  client.clear();
  return stale;
}

describe('createQueryClient: a move refused because the league follows FPL Draft', () => {
  it('fetches every league home again, so the screens learn the mode', async () => {
    expect(await staleAfter(new ApiError(409, problem('league-follows-fpl')))).toEqual([
      'league/lg_a',
      'league/lg_b',
    ]);
  });

  it('leaves the cache alone for any other refusal', async () => {
    expect(await staleAfter(new ApiError(409, problem('lineup-locked')))).toEqual([]);
    expect(await staleAfter(new TypeError('offline'))).toEqual([]);
  });
});
