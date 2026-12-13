import { expect, test, type Page } from './fixtures';

import { signIn } from './helpers';

// An imported league that follows FPL Draft (ADR 0018), on the mocks
// (apps/app/src/mocks/data.ts, FOLLOW_LEAGUE_ID): it is played here and
// also follows FPL Draft. Every move is made here (ADR 0019; trades:
// e2e/trades-in-app.spec.ts) and the screens say each sync makes rosters
// match FPL Draft, undoing moves made only here, without hiding a control;
// the feed shows a claim the last sync undid; Status says when the league
// last synced. The commissioner turns following off in settings and the
// note goes.
const FOLLOW = '/leagues/lg_01k7m2xq8rfv3c9a4t6wbn5hda';
const NOTE =
  'This league is played here and also follows FPL Draft: each sync makes rosters match FPL Draft, undoing moves made only here.';

/** Tabs keep earlier screens mounted but hidden: only ever match what is on screen. */
const visible = (page: Page, testId: string) =>
  page.locator(`[data-testid="${testId}"]:visible:not([inert] *)`);
const visibleStarting = (page: Page, prefix: string) =>
  page.locator(`[data-testid^="${prefix}"]:visible:not([inert] *)`);
const leagueNav = (page: Page) => page.getByRole('navigation', { name: 'League sections' });

test.describe('a league that follows FPL Draft', () => {
  test.beforeEach(async ({ page }) => signIn(page));

  test('Players: the note, with the sign and claim buttons as anywhere', async ({ page }) => {
    await page.goto(`${FOLLOW}/players`);
    await expect(visible(page, 'follow-fpl-note')).toHaveText(NOTE);
    const rows = visibleStarting(page, 'player-plr_');
    await expect(rows.first()).toBeVisible();
    await expect(visibleStarting(page, 'move-').first()).toBeVisible();
    await expect(page.getByTestId('card-follows-fpl')).toHaveCount(0);
  });

  test('Team: the lineup can be changed here', async ({ page }) => {
    await page.goto(`${FOLLOW}/team`);
    await expect(visible(page, 'lineup-open')).toBeVisible();
    await expect(visible(page, 'follow-fpl-note')).toHaveText(NOTE);
    await visible(page, 'view-list').click();
    await expect(visible(page, 'list-view')).toBeVisible();
    await expect(visible(page, 'swap-hint')).toHaveText('Tap a position to change your lineup');
    await expect(visibleStarting(page, 'lineup-swap-').first()).toBeVisible();
  });

  test('Waivers: claims can be reordered and cancelled here', async ({ page }) => {
    await page.goto(`${FOLLOW}/players/waivers`);
    await expect(visible(page, 'follow-fpl-note')).toHaveText(NOTE);
    await expect(visible(page, 'claims').or(visible(page, 'claims-empty'))).toBeVisible();
    await expect(page.getByText('Claims are made in FPL Draft.')).toHaveCount(0);
    if (await visible(page, 'claims').count())
      await expect(visibleStarting(page, 'claim-cancel-').first()).toBeVisible();
  });

  test('Activity: a claim the last sync undid', async ({ page }) => {
    await page.goto(`${FOLLOW}/activity`);
    await expect(visible(page, 'txn-move-undone').first()).toHaveText(
      /^Fireside Fixers — claimed .+, dropping .+ — was undone by the FPL Draft sync: it wasn't made in FPL Draft$/,
    );
    await expect(visible(page, 'txn-move-follow').first()).toHaveText('Undone by FPL Draft sync');
  });

  test('Status and settings; the commissioner stops following and the note goes', async ({
    page,
  }) => {
    await page.goto(FOLLOW);
    const status = visible(page, 'follow-fpl-status');
    await expect(status.getByTestId('fpl-last-synced')).toHaveText(
      /^Last synced from FPL Draft: 1[23]m ago$/,
    );
    await expect(status.getByTestId('fpl-next-sync')).toHaveText(/^Next sync in \d+m$/);
    await expect(status.getByTestId('fpl-sync-failure')).toHaveCount(0);

    // In-app navigation from here on: a reload would reset the mocks.
    await page
      .locator(
        '[data-testid="top-bar-settings"]:visible:not([inert] *), [data-testid="nav-settings"]:visible:not([inert] *)',
      )
      .first()
      .click();
    await expect(page).toHaveURL(new RegExp(`${FOLLOW}/settings$`));
    await expect(visible(page, 'follow-fpl-mode')).toHaveText(
      'Played here and synced from FPL Draft automatically: each sync makes rosters match FPL Draft, undoing moves made only here.',
    );
    await expect(visible(page, 'trade-review-fpl')).toHaveText('Set in FPL Draft');
    await expect(visible(page, 'settings-name-fpl')).toHaveText('Set in FPL Draft');
    await expect(visible(page, 'waiver-order-fpl')).toHaveText('Set in FPL Draft');
    await expect(visible(page, 'trade-review')).toHaveCount(0);
    await expect(visible(page, 'settings-name')).toHaveCount(0);
    await expect(visible(page, 'save-settings')).toHaveCount(0);

    // Cancelling changes nothing.
    await visible(page, 'follow-fpl-switch').click();
    const dialog = page.getByTestId('follow-fpl-confirm');
    await expect(dialog).toContainText(
      'Automatic syncs stop and moves made here stay. You can still re-sync by hand.',
    );
    await dialog.getByTestId('confirm-cancel').click();
    await expect(dialog).toHaveCount(0);
    await expect(visible(page, 'trade-review-fpl')).toBeVisible();

    await visible(page, 'follow-fpl-switch').click();
    await page.getByTestId('follow-fpl-confirm').getByTestId('confirm-ok').click();
    await expect(page.getByTestId('toast')).toContainText('Stopped following FPL Draft');
    await expect(visible(page, 'follow-fpl-mode')).toHaveText(
      'Played here only. Nothing syncs by itself.',
    );
    await expect(visible(page, 'trade-review')).toBeVisible();
    await expect(visible(page, 'settings-name')).toBeEditable();
    await expect(visible(page, 'save-settings')).toBeVisible();
    await expect(
      page
        .getByTestId('commissioner-moves-section')
        .locator('[data-testid^="commissioner-move-cmv_"]')
        .first(),
    ).toContainText('Changed the league to stop following FPL Draft (played here only).');

    // Back in the league: the note is gone; players can be signed as before.
    await visible(page, 'back-link').click();
    await leagueNav(page).getByRole('tab', { name: 'Players' }).click();
    await expect(page).toHaveURL(new RegExp(`${FOLLOW}/players$`));
    await expect(visibleStarting(page, 'move-').first()).toBeVisible();
    await expect(visible(page, 'follow-fpl-note')).toHaveCount(0);
  });
});
