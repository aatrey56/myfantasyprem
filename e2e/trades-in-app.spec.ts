import { expect, test, type Page } from './fixtures';

import { signIn } from './helpers';

// Trades in a league that follows FPL Draft (ADR 0019) on the mocks: the
// follow league (FOLLOW_LEAGUE_ID, the demo user is commissioner) always
// makes its trades here. The Trades screen explains that a sync settles
// them, the Trade button is there and the trade builder works; League
// settings has no switch for it. Signings stay with FPL Draft.
const FOLLOW = '/leagues/lg_01k7m2xq8rfv3c9a4t6wbn5hda';
const TRADES_NOTE =
  "Trades made here change rosters in this app only. FPL Draft is still the source of truth: the next sync replaces rosters with FPL Draft's, so make the same trade in FPL Draft to keep it.";

/** Tabs keep earlier screens mounted but hidden: only ever match what is on screen. */
const visible = (page: Page, testId: string) =>
  page.locator(`[data-testid="${testId}"]:visible:not([inert] *)`);
const leagueNav = (page: Page) => page.getByRole('navigation', { name: 'League sections' });

test.beforeEach(async ({ page }) => signIn(page));

test('a league that follows FPL Draft makes its trades here, with no setting for it', async ({
  page,
}) => {
  await page.goto(`${FOLLOW}/players/trades`);
  await expect(visible(page, 'trades-title')).toBeVisible();
  await expect(visible(page, 'trades-in-app-note')).toHaveText(TRADES_NOTE);
  await expect(visible(page, 'follow-fpl-note')).toHaveCount(0);
  await expect(visible(page, 'new-trade')).toBeVisible();

  // In-app navigation from here on: a reload would reset the mocks.
  await page
    .locator(
      '[data-testid="top-bar-settings"]:visible:not([inert] *), [data-testid="nav-settings"]:visible:not([inert] *)',
    )
    .first()
    .click();
  await expect(page).toHaveURL(new RegExp(`${FOLLOW}/settings$`));
  await expect(visible(page, 'follow-fpl-switch')).toBeVisible();
  await expect(page.getByTestId('trades-in-app-setting')).toHaveCount(0);
  await expect(page.getByText('Allow trades in the app (trial)')).toHaveCount(0);

  await visible(page, 'back-link').click();
  await leagueNav(page).getByRole('tab', { name: 'Players' }).click();
  // Signings are still FPL Draft's.
  await expect(visible(page, 'follow-fpl-note')).toBeVisible();
  await visible(page, 'open-trades').click();
  await expect(page).toHaveURL(new RegExp(`${FOLLOW}/players/trades`));
  await visible(page, 'new-trade').click();
  await expect(visible(page, 'trade-teams')).toBeVisible();
  await expect(visible(page, 'trade-follows-fpl')).toHaveCount(0);
});
