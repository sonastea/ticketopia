// Run with TestMariaDBSameNightBrowserReview against its isolated accounts.
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const assert = require('node:assert/strict');
const base = process.env.SAVED_BASE_URL;

(async () => {
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_EXECUTABLE,
    ignoreDefaultArgs: ['--disable-back-forward-cache'] });
  try {
    const owner = await browser.newContext();
    const other = await browser.newContext();
    const cookie = value => [{ name: 'ticketopia_session', value, url: base }];
    await owner.addCookies(cookie(process.env.SAVED_FIXTURE_TOKEN));
    await other.addCookies(cookie(process.env.SAVED_OTHER_TOKEN));
    const page = await owner.newPage();
    const id = 'ticketmaster:Browser_0';
    const setPlan = async (context, eventID) => {
      const me = await (await context.request.get(base + '/api/v1/me')).json();
      const result = await context.request.put(base + '/api/v1/me/event-interests/' + eventID, {
        headers: { 'X-CSRF-Token': me.csrf_token }, data: { stage: 'going', visibility: 'private' }
      });
      assert.equal(result.status(), 201);
      return result.json();
    };
    // Each viewer has a different private plan. A positive match for Bob
    // distinguishes a successful account refresh from an empty or broken page.
    const alicePlan = await setPlan(owner, 'ticketmaster:Browser_1');
    const bobPlan = await setPlan(other, 'ticketmaster:Browser_2');
    const switchViewer = token => owner.addCookies(cookie(token));
    const expectPlan = async (section, plan) => {
      await page.locator(`[data-event-section-region][data-section="${section}"]:not([aria-busy])`).waitFor();
      const notes = page.locator('[data-same-night]');
      await notes.filter({ hasText: plan.event.name }).waitFor();
      assert.equal(await notes.count(), 1, 'Only the current viewer’s same-night plan is present');
    };
    await page.goto(base + '/events/' + id);
    await expectPlan('overview', alicePlan);
    await switchViewer(process.env.SAVED_OTHER_TOKEN);
    await page.locator('[data-event-section="community"]').click();
    await expectPlan('community', bobPlan);
    await page.goBack();
    await expectPlan('overview', bobPlan);

    // Also revisit a whole document last seen as Alice, rather than just a
    // section history entry. The browser may restore or refetch the document.
    await switchViewer(process.env.SAVED_FIXTURE_TOKEN);
    await page.reload();
    await expectPlan('overview', alicePlan);
    await page.evaluate(() => {
      window.addEventListener('pageshow', event => {
        if (event.persisted) {
          window.restoredPlanText = document.querySelector('[data-same-night]')?.textContent || '';
        }
      }, { once: true });
    });
    await page.goto(base + '/me/interests');
    await switchViewer(process.env.SAVED_OTHER_TOKEN);
    await page.goBack();
    await expectPlan('overview', bobPlan);
    const restoredText = await page.evaluate(() => window.restoredPlanText || '');
    assert.ok(!restoredText.includes(alicePlan.event.name), 'Restoring a cached page must not briefly reveal Alice’s plan');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
