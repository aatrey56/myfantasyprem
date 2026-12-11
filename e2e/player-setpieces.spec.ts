import { expect, test } from './fixtures';

import { LEAGUE, signIn } from './helpers';

test.beforeEach(async ({ page }) => signIn(page));

// The mock world (apps/app/src/mocks/set-pieces.ts) gives each club's best
// forward or midfielder its first penalty; the Players tab lists the top
// scorer first, who is one.
test('the card shows set pieces and xG above the season table', async ({ page }) => {
  await page.goto(`${LEAGUE}/players`);
  const first = page.locator('[data-testid^="player-plr_"]:visible:not([inert] *)').first();
  await expect(first).toBeVisible();
  await first.click();
  const card = page.locator('[data-testid="player-card"]:visible:not([inert] *)');
  await expect(card.getByTestId('card-setpieces')).toContainText(
    /Penalties (1st|2nd) · Corners (\d+(st|nd|rd|th)|–) · Direct FKs (1st|–)/,
  );
  await expect(card.getByTestId('xg-tile-xg')).toHaveText(/^xG\s*\d+\.\d\d$/);
  await expect(card.getByTestId('xg-tile-xg90')).toHaveText(/^xG\/90\s*\d+\.\d\d$/);
  const extras = (await card.getByTestId('card-extras').boundingBox())!;
  const season = (await card.getByTestId('card-season').boundingBox())!;
  expect(extras.y + extras.height).toBeLessThan(season.y);
});
