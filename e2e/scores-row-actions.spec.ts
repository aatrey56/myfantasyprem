import { expect, test, type Locator, type Page } from './fixtures';

import { signIn } from './helpers';

// SCORES box score interactions on the mocks: a long press on a player row
// opens its menu (another manager's player: Go to matchup, Trade for him);
// a free agent's long press opens him on the league's Players tab; a tap
// on the points opens their breakdown for that fixture.

test.beforeEach(async ({ page }) => signIn(page));
test.use({ viewport: { width: 390, height: 844 } });

/** Sections keep earlier screens mounted but hidden: only match what is on screen. */
const visible = (page: Page, testId: string) =>
  page.locator(`[data-testid="${testId}"]:visible:not([inert] *)`);
const fixtures = (page: Page) =>
  page.locator('[data-testid^="fixture-fx_"]:visible:not([inert] *)');
const playerRows = (page: Page) =>
  visible(page, 'fixture-detail').locator('[data-testid^="fx-player-plr_"]');

/** Opens gameweek 7's fixtures until `pick` finds a row; returns it. */
async function findRow(page: Page, pick: (rows: Locator) => Locator): Promise<Locator> {
  for (let i = 0; i < 10; i++) {
    await page.goto('/scores?gw=7');
    await expect(fixtures(page)).toHaveCount(10);
    await fixtures(page).nth(i).click();
    await expect(visible(page, 'fixture-detail')).toBeVisible();
    const row = pick(playerRows(page)).first();
    if ((await row.count()) > 0) return row;
  }
  throw new Error('no fixture has such a row');
}

/** A held press (~0.7s) on the row's main area: the web's long press. */
async function longPress(page: Page, row: Locator) {
  const box = (await row.getByTestId('fx-player-main').boundingBox())!;
  await page.mouse.move(box.x + 40, box.y + box.height / 2);
  await page.mouse.down();
  await page.waitForTimeout(700);
  await page.mouse.up();
}

test("long press on another manager's player: Go to matchup opens his matchup", async ({
  page,
}) => {
  const row = await findRow(page, (rows) =>
    rows.filter({ has: page.getByTestId('owner-badge') }).filter({
      hasNot: page.getByTestId('owner-badge-mine'),
    }),
  );
  const name = (await row.getByTestId('fx-player-main').getAttribute('aria-label'))!.split(',')[0]!;
  await longPress(page, row);
  const menu = visible(page, 'row-actions');
  await expect(menu).toBeVisible();
  await expect(menu.getByRole('button', { name: 'Go to matchup' })).toBeVisible();
  await expect(menu.getByTestId('row-action-trade')).toContainText('Trade for');
  // The long press did not also open the player card.
  await expect(page).toHaveURL(/\/scores\/fx_/);
  expect(name.length).toBeGreaterThan(0);

  await menu.getByTestId('row-action-matchup').click();
  await expect(page).toHaveURL(/\/leagues\/lg_[0-9a-z]{26}\/matchup\/7\/mu_[0-9a-z]{26}$/);
});

test('long press on a free agent opens the Players tab scrolled to him, highlighted', async ({
  page,
}) => {
  const row = await findRow(page, (rows) =>
    rows.filter({ hasNot: page.getByTestId('owner-badges') }),
  );
  const id = (await row.getAttribute('data-testid'))!.replace('fx-player-', '');
  await longPress(page, row);
  await expect(page).toHaveURL(/\/leagues\/lg_[0-9a-z]{26}\/players/);
  // One locator: the highlight lasts two seconds, too short for two waits in a row.
  const focused = visible(page, 'player-focused').filter({
    has: page.getByTestId(`player-${id}`),
  });
  await expect(focused).toBeInViewport();
  await expect(visible(page, 'players-scope-title')).toHaveText('Available');
  // The highlight fades after about two seconds; the URL drops ?focus=.
  await expect(focused).toHaveCount(0, { timeout: 5_000 });
  await expect(page).not.toHaveURL(/focus=/);
});

test("a tap on a player's points opens that fixture's breakdown", async ({ page }) => {
  const row = await findRow(page, (rows) =>
    rows.filter({ has: page.locator('[data-testid="fx-player-points"]:not(:text-is("0"))') }),
  );
  const total = (await row.getByTestId('fx-player-points').textContent())!;
  const name = (await row.getByTestId('fx-player-main').getAttribute('aria-label'))!
    .replace(/^Player card for /, '')
    .split(',')[0]!;
  // A screen reader hears whose points they are.
  await expect(row.getByTestId('fx-player-points-button')).toHaveAttribute(
    'aria-label',
    `${name}, ${total} points`,
  );
  await row.getByTestId('fx-player-points-button').click();
  const sheet = visible(page, 'fixture-breakdown');
  await expect(sheet).toBeVisible();
  await expect(sheet.getByTestId('breakdown-total')).toHaveText(total);
  // The lines add up to the total ("Goals: 1, 4 points").
  const labels = await sheet
    .getByTestId('breakdown-line')
    .evaluateAll((els) => els.map((e) => e.getAttribute('aria-label') ?? ''));
  expect(labels.length).toBeGreaterThan(0);
  const sum = labels.reduce((s, l) => s + Number(/, (-?\d+) points$/.exec(l)![1]), 0);
  expect(sum).toBe(Number(total));
  // Not the card: the box score is still under it.
  await expect(page).toHaveURL(/\/scores\/fx_/);
});

test('right click opens the menu on a desktop browser', async ({ page, isMobile }) => {
  test.skip(isMobile, 'a mouse right click; phones use the long press');
  const row = await findRow(page, (rows) => rows.filter({ has: page.getByTestId('owner-badge') }));
  await row.getByTestId('fx-player-main').click({ button: 'right' });
  await expect(visible(page, 'row-actions')).toBeVisible();
});
