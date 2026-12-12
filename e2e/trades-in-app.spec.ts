import { expect, test, type Page } from './fixtures';

import { signIn } from './helpers';

// The in-app trades trial (ADR 0019) on the mocks: the follow league
// (FOLLOW_LEAGUE_ID, the demo user is commissioner) refuses trades until the
// commissioner turns "Allow trades in the app (trial)" on in League
// settings; then the Trades screen explains the trial, the Trade button is
// back and the trade builder works. Signings stay with FPL Draft.
const FOLLOW = '/leagues/lg_01k7m2xq8rfv3c9a4t6wbn5hda';
const TRIAL_NOTE =
  "Trades made here change rosters in this app only. FPL Draft is still the source of truth: the next sync replaces rosters with FPL Draft's, so make the same trade in FPL Draft to keep it.";

/** Tabs keep earlier screens mounted but hidden: only ever match what is on screen. */
const visible = (page: Page, testId: string) =>
  page.locator(`[data-testid="${testId}"]:visible:not([inert] *)`);
const leagueNav = (page: Page) => page.getByRole('navigation', { name: 'League sections' });

test.beforeEach(async ({ page }) => signIn(page));

test('the commissioner turns trades in the app on and the Trade button comes back', async ({
  page,
}) => {
  await page.goto(`${FOLLOW}/players/trades`);
  await expect(visible(page, 'trades-title')).toBeVisible();
  await expect(visible(page, 'new-trade')).toHaveCount(0);
  await expect(visible(page, 'trades-in-app-note')).toHaveCount(0);

  // In-app navigation from here on: a reload would reset the mocks.
  await page
    .locator(
      '[data-testid="top-bar-settings"]:visible:not([inert] *), [data-testid="nav-settings"]:visible:not([inert] *)',
    )
    .first()
    .click();
  await expect(page).toHaveURL(new RegExp(`${FOLLOW}/settings$`));
  const setting = visible(page, 'trades-in-app-setting');
  await expect(setting).toContainText('Allow trades in the app (trial)');
  await expect(setting.getByTestId('trades-in-app-note')).toHaveText(TRIAL_NOTE);
  await setting.getByTestId('trades-in-app-switch').click();
  await expect(page.getByTestId('toast')).toContainText('Trades in the app on');
  await expect(
    page
      .getByTestId('commissioner-moves-section')
      .locator('[data-testid^="commissioner-move-cmv_"]')
      .first(),
  ).toContainText(
    'Changed the league to allow trades in the app (trial; FPL Draft stays the source of truth).',
  );

  await visible(page, 'back-link').click();
  await leagueNav(page).getByRole('tab', { name: 'Players' }).click();
  // Signings are still FPL Draft's.
  await expect(visible(page, 'follow-fpl-note')).toBeVisible();
  await visible(page, 'open-trades').click();
  await expect(page).toHaveURL(new RegExp(`${FOLLOW}/players/trades`));
  await expect(visible(page, 'trades-in-app-note')).toHaveText(TRIAL_NOTE);
  await expect(visible(page, 'follow-fpl-note')).toHaveCount(0);
  await visible(page, 'new-trade').click();
  await expect(visible(page, 'trade-teams')).toBeVisible();
  await expect(visible(page, 'trade-follows-fpl')).toHaveCount(0);
});
