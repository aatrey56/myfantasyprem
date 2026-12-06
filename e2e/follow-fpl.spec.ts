import { expect, test, type Page } from './fixtures';

import { signIn } from './helpers';

// An imported league that follows FPL Draft (ADR 0018), on the mocks
// (apps/app/src/mocks/data.ts, FOLLOW_LEAGUE_ID): everyone plays on FPL
// Draft and the league here is a live mirror. Where a move would be made the
// app says it is made in FPL Draft and offers no move; Status says when the
// league last synced. The commissioner turns following off in settings and
// the moves come back.
const FOLLOW = '/leagues/lg_01k7m2xq8rfv3c9a4t6wbn5hda';
const NOTE = 'Moves are made in FPL Draft. This league updates from it automatically.';

/** Tabs keep earlier screens mounted but hidden: only ever match what is on screen. */
const visible = (page: Page, testId: string) =>
  page.locator(`[data-testid="${testId}"]:visible:not([inert] *)`);
const visibleStarting = (page: Page, prefix: string) =>
  page.locator(`[data-testid^="${prefix}"]:visible:not([inert] *)`);
const leagueNav = (page: Page) => page.getByRole('navigation', { name: 'League sections' });

test.describe('a league that follows FPL Draft', () => {
  test.beforeEach(async ({ page }) => signIn(page));

  test('Players: the note, the list and the card, with no sign, claim or trade', async ({
    page,
  }) => {
    await page.goto(`${FOLLOW}/players`);
    await expect(visible(page, 'follow-fpl-note')).toHaveText(NOTE);
    const rows = visibleStarting(page, 'player-plr_');
    await expect(rows.first()).toBeVisible();
    await expect(visibleStarting(page, 'move-')).toHaveCount(0);
    await expect(visibleStarting(page, 'trade-for-')).toHaveCount(0);
    await rows.first().click();
    const card = visible(page, 'player-card');
    await expect(card.getByTestId('card-follows-fpl')).toHaveText('Moves are made in FPL Draft.');
    for (const id of ['card-add', 'card-claim', 'card-trade', 'card-drop'])
      await expect(card.getByTestId(id)).toHaveCount(0);
  });

  test('Trades: no Trade button, and the trade builder explains instead', async ({ page }) => {
    await page.goto(`${FOLLOW}/players/trades`);
    await expect(visible(page, 'follow-fpl-note')).toHaveText(NOTE);
    await expect(visible(page, 'trades-title')).toBeVisible();
    await expect(visible(page, 'new-trade')).toHaveCount(0);
    await page.goto(`${FOLLOW}/players/trades/new`);
    await expect(visible(page, 'trade-follows-fpl')).toContainText('Trades are made in FPL Draft');
    await expect(visible(page, 'trade-teams')).toHaveCount(0);
  });

  test('Team: the lineup shows, with no way to swap', async ({ page }) => {
    await page.goto(`${FOLLOW}/team`);
    await expect(visible(page, 'lineup-open')).toBeVisible();
    await expect(visible(page, 'follow-fpl-note')).toHaveText(NOTE);
    await visible(page, 'view-list').click();
    await expect(visible(page, 'list-view')).toBeVisible();
    await expect(visible(page, 'swap-hint')).toHaveCount(0);
    await expect(visibleStarting(page, 'lineup-swap-')).toHaveCount(0);
    await expect(page.getByRole('button', { name: /^Swap / })).toHaveCount(0);
  });

  test('Status and settings; the commissioner stops following and the moves come back', async ({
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
      'Moves are made in FPL Draft and sync here automatically.',
    );
    await expect(visible(page, 'trade-review-fpl')).toHaveText(
      "FPL Draft reviews this league's trades.",
    );
    await expect(visible(page, 'settings-name-fpl')).toHaveText('Set in FPL Draft');
    await expect(visible(page, 'waiver-order-fpl')).toHaveText('Set in FPL Draft');
    await expect(visible(page, 'trade-review')).toHaveCount(0);
    await expect(visible(page, 'settings-name')).toHaveCount(0);
    await expect(visible(page, 'save-settings')).toHaveCount(0);

    // Cancelling changes nothing.
    await visible(page, 'follow-fpl-switch').click();
    const dialog = page.getByTestId('follow-fpl-confirm');
    await expect(dialog).toContainText(
      'Moves will be made here from now on and automatic syncs stop. You can still re-sync by hand.',
    );
    await dialog.getByTestId('confirm-cancel').click();
    await expect(dialog).toHaveCount(0);
    await expect(visible(page, 'trade-review-fpl')).toBeVisible();

    await visible(page, 'follow-fpl-switch').click();
    await page.getByTestId('follow-fpl-confirm').getByTestId('confirm-ok').click();
    await expect(page.getByTestId('toast')).toContainText('Stopped following FPL Draft');
    await expect(visible(page, 'follow-fpl-mode')).toHaveText(
      'Moves are made here. Nothing syncs by itself.',
    );
    await expect(visible(page, 'trade-review')).toBeVisible();
    await expect(visible(page, 'settings-name')).toBeEditable();
    await expect(visible(page, 'save-settings')).toBeVisible();
    await expect(
      page
        .getByTestId('commissioner-moves-section')
        .locator('[data-testid^="commissioner-move-cmv_"]')
        .first(),
    ).toContainText('Changed the league to stop following FPL Draft (moves are made here).');

    // Back in the league: the note is gone and players can be signed again.
    await visible(page, 'back-link').click();
    await leagueNav(page).getByRole('tab', { name: 'Players' }).click();
    await expect(page).toHaveURL(new RegExp(`${FOLLOW}/players$`));
    await expect(visibleStarting(page, 'move-').first()).toBeVisible();
    await expect(visible(page, 'follow-fpl-note')).toHaveCount(0);
  });
});
