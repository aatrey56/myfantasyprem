import { expect, test, type Page } from './fixtures';

import { LEAGUE, overflowingElements, signIn } from './helpers';

// Match tab: my matchup on top (score header, then the two teams compared
// side by side and their meetings this season), the lineups, then every
// matchup in the gameweek as compact cards that pick the one on top.

test.beforeEach(async ({ page }) => signIn(page));

/** Tabs keep earlier screens mounted but hidden: only ever match what is on screen. */
const visible = (page: Page, testId: string) =>
  page.locator(`[data-testid="${testId}"]:visible:not([inert] *)`);

const starterIds = (page: Page) =>
  visible(page, 'h2h-starters')
    .locator('[data-testid^="open-card-"]')
    .evaluateAll((els) => els.map((e) => e.getAttribute('data-testid')));

const headerNames = (page: Page) =>
  Promise.all([
    visible(page, 'score-left-name').innerText(),
    visible(page, 'score-right-name').innerText(),
  ]);

const cards = (page: Page) =>
  page.locator(
    '[data-testid="matchup-list"]:visible:not([inert] *) [data-testid^="matchup-row-mu_"]',
  );

async function pick(page: Page, gw: number) {
  await visible(page, 'score-header').getByTestId('gw-picker').click();
  await page.getByTestId(`gw-option-${gw}`).click();
  await expect(page.getByTestId(`gw-option-${gw}`)).toHaveCount(0);
}

/**
 * Each numeric comparison row marks the side the numbers favour: more is
 * better, except league position and points against. Read off the page.
 */
async function expectBetterSides(page: Page, names: string[]) {
  const comparison = visible(page, 'h2h-comparison');
  const num = (t: string) => (t.trim() === '–' ? null : Number(t.replace(/[#%]/g, '')));
  for (const [key, lowerWins] of [
    ['rank', true],
    ['avg', false],
    ['against', true],
    ['high', false],
    ['startSit', false],
  ] as const) {
    const l = num(await comparison.getByTestId(`compare-${key}-left`).innerText());
    const r = num(await comparison.getByTestId(`compare-${key}-right`).innerText());
    const label = (await comparison.getByTestId(`compare-row-${key}`).getAttribute('aria-label'))!;
    if (l === null || r === null || l === r) {
      expect(label, key).not.toContain('Better');
    } else {
      const better = l > r !== lowerWins ? names[0] : names[1];
      expect(label, key).toContain(`Better: ${better}`);
    }
  }
}

test.describe('phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

  test('my matchup on top with the comparison; compact cards below', async ({ page }) => {
    await page.goto(`${LEAGUE}/matchup`);
    await expect(visible(page, 'h2h-starters')).toBeVisible();
    const names = await headerNames(page);
    expect(names[0]).toBe('Sunday League Heroes');
    await expect(visible(page, 'back-to-my-matchup')).toHaveCount(0);

    // The comparison sits right under the score header.
    const header = (await visible(page, 'score-header').boundingBox())!;
    const comparison = visible(page, 'h2h-comparison');
    const box = (await comparison.boundingBox())!;
    expect(box.y).toBeGreaterThan(header.y + header.height - 1);
    expect(box.y - (header.y + header.height)).toBeLessThanOrEqual(16);
    for (const key of ['rank', 'record', 'streak', 'form', 'avg', 'against', 'high', 'startSit'])
      await expect(comparison.getByTestId(`compare-row-${key}`)).toBeVisible();
    await expect(comparison.getByTestId('compare-rank-left')).toHaveText(/^#\d+$/);
    await expect(comparison.getByTestId('compare-record-left')).toHaveText(/^\d+-\d+-\d+$/);
    await expect(comparison.getByTestId('compare-streak-right')).toHaveText(/^[▲▼=]\d[WDL]$/);
    await expect(comparison.getByTestId('compare-avg-left')).toHaveText(/^\d+\.\d$/);
    await expect(comparison.getByTestId('compare-startSit-left')).toHaveText(/^\d+%$/);
    // Live: starters played, who is yet to play, and the meetings.
    await expect(comparison.getByTestId('compare-played-left')).toHaveText(/^\d+\/11$/);
    await expect(comparison.getByTestId('yet-to-play-left')).toBeVisible();
    await expect(comparison.getByTestId('h2h-meetings')).toBeVisible();
    await expectBetterSides(page, names);

    // Compact cards: well under half of the old 190pt hero cards, each with
    // rank, record and run for both teams, the score and the state.
    const all = cards(page);
    const n = await all.count();
    expect(n).toBeGreaterThanOrEqual(4);
    for (let i = 0; i < n; i++) {
      const card = all.nth(i);
      expect((await card.boundingBox())!.height).toBeLessThanOrEqual(96);
      await expect(card.locator('[data-testid^="matchup-state-"]')).toHaveText('Live');
      await expect(
        card.locator('[data-testid^="matchup-points-"][data-testid$="-left"]'),
      ).toHaveText(/^\d+$/);
    }
    const mine = all.first();
    await expect(mine).toContainText('Sunday League Heroes');
    await expect(mine.getByTestId('matchup-rank-left')).toHaveText(/^#\d+$/);
    await expect(mine.getByTestId('matchup-record-left')).toHaveText(/^\d+-\d+-\d+ [▲▼=]\d[WDL]$/);
    await expect(mine.getByTestId('matchup-record-right')).toHaveText(/^\d+-\d+-\d+ [▲▼=]\d[WDL]$/);
    await expect(mine).toHaveAccessibleName(/Your matchup$/);
    // Mine: a thick accent edge; the open one (also mine): an accent border.
    const edge = await mine.evaluate((el) => getComputedStyle(el).borderLeftWidth);
    expect(edge).toBe('4px');
    await expect(mine).toHaveAttribute('aria-current', 'true');
    // One column on a phone.
    const [a, b] = [(await all.nth(0).boundingBox())!, (await all.nth(1).boundingBox())!];
    expect(b.y).toBeGreaterThanOrEqual(a.y + a.height);
    expect(await overflowingElements(page)).toEqual([]);
  });

  test('a card picks the matchup on top; "Your matchup" goes back', async ({ page }) => {
    await page.goto(`${LEAGUE}/matchup`);
    await expect(visible(page, 'h2h-starters')).toBeVisible();
    const before = await starterIds(page);
    const mine = await headerNames(page);
    const other = cards(page).filter({ hasNotText: 'League average' }).nth(1);
    const otherName = await other.getByTestId('matchup-name-left').innerText();
    await other.scrollIntoViewIfNeeded();
    await other.click();
    await expect(visible(page, 'score-left-name')).toHaveText(otherName);
    await expect(other).toHaveAttribute('aria-current', 'true');
    await expect.poll(() => starterIds(page)).not.toEqual(before);
    await expect(page).toHaveURL(new RegExp(`${LEAGUE}/matchup$`));
    // Scrolled back to the top, the comparison now of the picked pair.
    await expect(visible(page, 'score-header')).toBeInViewport();
    await expectBetterSides(page, await headerNames(page));

    await visible(page, 'back-to-my-matchup').click();
    await expect.poll(() => headerNames(page)).toEqual(mine);
    await expect.poll(() => starterIds(page)).toEqual(before);
    await expect(visible(page, 'back-to-my-matchup')).toHaveCount(0);
  });

  test("a meeting's result shows this season, and again when they meet next", async ({ page }) => {
    // GW 6 is final; the demo schedule (9 rounds) pairs the same teams again in GW 15.
    await page.goto(`${LEAGUE}/matchup?gw=6`);
    await expect(visible(page, 'score-state')).toHaveText('Final');
    const l = await visible(page, 'score-left-points').innerText();
    const r = await visible(page, 'score-right-points').innerText();
    const result = Number(l) > Number(r) ? 'W' : Number(l) < Number(r) ? 'L' : 'D';
    const meeting = visible(page, 'h2h-meeting-6');
    await expect(meeting).toContainText(`${l} – ${r}`);
    await expect(meeting).toContainText(result);
    const names = await headerNames(page);
    await pick(page, 15);
    await expect(visible(page, 'matchup-preview')).toBeVisible();
    await expect.poll(() => headerNames(page)).toEqual(names);
    await expect(visible(page, 'h2h-meeting-6')).toContainText(`${l} – ${r}`);
    await expect(visible(page, 'h2h-meetings-record')).toHaveText(
      result === 'W' ? '1-0-0' : result === 'D' ? '0-1-0' : '0-0-1',
    );
    // A preview: no lineups yet, so no starters-played row.
    await expect(visible(page, 'h2h-comparison').getByTestId('compare-row-played')).toHaveCount(0);
    // Every card a scheduled pairing.
    await expect(cards(page).first().locator('[data-testid^="matchup-state-"]')).toHaveText('vs');
    expect(await overflowingElements(page)).toEqual([]);
  });
});

test.describe('desktop', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test('the cards sit in a column on the right and pick the matchup on top', async ({ page }) => {
    await page.goto(`${LEAGUE}/matchup`);
    await expect(visible(page, 'h2h-comparison')).toBeVisible();
    const list = (await visible(page, 'matchup-list').boundingBox())!;
    const comparison = (await visible(page, 'h2h-comparison').boundingBox())!;
    expect(list.x).toBeGreaterThan(comparison.x + comparison.width);
    const third = cards(page).nth(2);
    const name = await third.getByTestId('matchup-name-left').innerText();
    await third.click();
    await expect(visible(page, 'score-left-name')).toHaveText(name);
    await expect(visible(page, 'back-to-my-matchup')).toBeVisible();
    expect(await overflowingElements(page)).toEqual([]);
  });

  test('a gameweek step opens on my matchup', async ({ page }) => {
    await page.goto(`${LEAGUE}/matchup`);
    await cards(page).nth(1).click();
    await expect(visible(page, 'back-to-my-matchup')).toBeVisible();
    await visible(page, 'gw-prev').click();
    await expect(visible(page, 'gw-label')).toHaveText('GW 6');
    await expect(visible(page, 'score-left-name')).toHaveText('Sunday League Heroes');
    await expect(visible(page, 'back-to-my-matchup')).toHaveCount(0);
  });
});
