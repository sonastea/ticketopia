// Run with TestMariaDBSameNightBrowserReview against its isolated accounts.
const playwright = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const base = process.env.SAVED_BASE_URL;

(async () => {
  const engine = process.env.BROWSER_ENGINE || 'chromium';
  const browser = await playwright[engine].launch(engine === 'chromium' ? {
    executablePath: process.env.CHROMIUM_EXECUTABLE, ignoreDefaultArgs: ['--disable-back-forward-cache'],
  } : {});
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
      assert.ok(await notes.getByText('Only you can see this.', { exact: true }).isVisible(),
        'The heads-up explains its visibility without opening privacy help');
    };
    await page.goto(base + '/events/' + id);
    await expectPlan('overview', alicePlan);
    const planSummary = await page.locator('[data-same-night]').ariaSnapshot();
    assert.match(planSummary, /7:00 PM · Arena/);
    assert.ok(planSummary.indexOf(alicePlan.event.name) < planSummary.indexOf('Only you can see this.'),
      'The private plan announces the show first, followed by its practical details and audience');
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

    await page.goto(base + process.env.SAVED_SEARCH_PATH);
    await page.locator('.event-link').first().click();
    await expectPlan('overview', bobPlan);
    await switchViewer(process.env.SAVED_FIXTURE_TOKEN);
    await page.locator('#event-context [data-event-section="community"]').click();
    await expectPlan('community', alicePlan);
    await page.reload();
    await expectPlan('community', alicePlan);

    // Headless tabs do not reliably become hidden when another tab activates.
    // Exercise those lifecycle events against the real authenticated fragment.
    await page.evaluate(() => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: true });
      document.dispatchEvent(new Event('visibilitychange'));
    });
    assert.equal(await page.locator('[data-same-night]').count(), 0);
    await switchViewer(process.env.SAVED_OTHER_TOKEN);
    await page.evaluate(() => {
      delete document.hidden;
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await expectPlan('community', bobPlan);

    const phoneOptions = {viewport: {width: 320, height: 568}, hasTouch: true, reducedMotion: 'reduce', serviceWorkers: 'block'};
    const phone = await browser.newContext(phoneOptions);
    await phone.addCookies(cookie(process.env.SAVED_OTHER_TOKEN));
    let collection = await phone.newPage();
    const enlargeDocument = async route => {
      const response = await route.fetch();
      const body = (await response.text()).replace('</head>', '<style>html { font-size: 200%; }</style></head>');
      await route.fulfill({response, body});
    };
    await collection.goto(base + '/me/interests');
    const stageFilters = () => collection.getByRole('navigation', {name: 'Filter event interest'});
    const eventLinks = () => collection.locator('#event-list .event-link');
    let filters = stageFilters();
    assert.equal(await collection.locator('[data-interest-row-stage]:visible').textContent(), 'Going');
    const stageURL = stage => url => url.pathname === '/me/interests' && url.searchParams.get('stage') === stage;
    const focusedStage = () => collection.waitForFunction(() =>
      document.querySelector('[data-interest-stage-filter] [aria-current="page"]') === document.activeElement, null, {timeout: 6000});
    const clearsOverlays = link => link.evaluate(node => {
      const box = node.getBoundingClientRect();
      return box.top >= 0 && box.bottom <= innerHeight && [...node.getClientRects()].every(rect =>
        node.contains(document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2)));
    });
    await filters.getByRole('link', {name: 'Going', exact: true}).tap();
    await collection.waitForURL(stageURL('going'));
    await focusedStage();
    assert.equal(await filters.locator('[aria-current="page"]').textContent(), 'Going');
    let rows = eventLinks();
    assert.equal(await rows.count(), 1, 'Only the active account’s Going row is shown');
    assert.equal(await rows.textContent(), bobPlan.event.name);
    assert.ok(await collection.getByText('Last known: On sale', {exact: true}).isVisible(), 'Stored sale status is labeled on the event card');
    for (const enlarged of [false, true]) {
      if (enlarged) {
        const enlargedPhone = await browser.newContext(phoneOptions);
        await enlargedPhone.addCookies(cookie(process.env.SAVED_OTHER_TOKEN));
        collection = await enlargedPhone.newPage();
        await collection.route('**/me/interests*', enlargeDocument);
        await collection.goto(base + '/me/interests');
        filters = stageFilters();
        rows = eventLinks();
        await filters.getByRole('link', {name: 'Went', exact: true}).press('Enter');
        await collection.waitForURL(stageURL('went'));
        await focusedStage();
        await collection.evaluate(() => document.fonts.ready);
        assert.ok(await clearsOverlays(collection.getByText('No events marked Went.', {exact: true})),
          'Empty results are visible immediately after filtering at 200% text');
        await filters.getByRole('link', {name: 'Going', exact: true}).press('Enter');
        await collection.waitForURL(stageURL('going'));
        await focusedStage();
      }
      await collection.evaluate(() => document.fonts.ready);
      await collection.waitForFunction(position =>
        getComputedStyle(document.querySelector('.bottom-nav')).position === position,
        enlarged ? 'static' : 'sticky', {timeout: 6000});
      const dimensions = await filters.locator('a').evaluateAll(links => links.map(link => {
        const rect = link.getBoundingClientRect();
        return { width: rect.width, height: rect.height, row: link.offsetTop };
      }));
      assert.ok(await collection.evaluate(() => document.documentElement.scrollWidth <= innerWidth) &&
        new Set(dimensions.map(link => link.row)).size <= 2 &&
        dimensions.every(link => link.width >= 44 && link.height >= 44), JSON.stringify(dimensions));
      assert.ok(await clearsOverlays(filters.locator('[aria-current="page"]')), 'The focused filter is clear of navigation overlays');
      assert.ok(await clearsOverlays(filters), await filters.evaluate(node => JSON.stringify({
        box: node.getBoundingClientRect(), margin: getComputedStyle(node.querySelector('[aria-current="page"]')).scrollMarginBlockStart,
      })));
      const heading = collection.getByRole('heading', {name: 'Events', exact: true});
      assert.ok(await clearsOverlays(heading), await heading.evaluate(node => JSON.stringify(node.getBoundingClientRect())));
      assert.ok(await clearsOverlays(rows), await rows.evaluate(node => JSON.stringify(node.getBoundingClientRect())));
      if (process.env.INTEREST_STAGE_SCREENSHOTS) {
        fs.mkdirSync(process.env.INTEREST_STAGE_SCREENSHOTS, {recursive: true});
        await collection.screenshot({path: path.join(process.env.INTEREST_STAGE_SCREENSHOTS, enlarged ? 'going-enlarged.png' : 'going-phone.png')});
      }
    }
    if (process.env.AXE_SCRIPT) {
      await collection.addScriptTag({path: process.env.AXE_SCRIPT});
      const violations = await collection.evaluate(async () => (await axe.run()).violations.map(v => v.id));
      assert.deepEqual(violations, []);
    }
    if (engine === 'chromium') {
      await collection.emulateMedia({forcedColors: 'active'});
      await collection.keyboard.press('Tab');
      assert.ok(await filters.getByRole('link', {name: 'Went', exact: true}).evaluate(link => link === document.activeElement));
      await collection.keyboard.press('Shift+Tab');
      assert.equal(await filters.locator('[aria-current="page"]').evaluate(el => getComputedStyle(el).outlineStyle), 'solid');
      await collection.emulateMedia({forcedColors: 'none'});
    }
    await rows.tap();
    await collection.waitForURL('**/events/**');
    assert.equal(new URL(collection.url()).searchParams.get('return_to'), '/me/interests?stage=going');
    await collection.getByRole('button', {name: /^Not going to /}).tap();
    await collection.locator('[data-attendance-stage="interested"]').waitFor();
    await collection.getByRole('link', {name: 'Back to Interests'}).tap();
    await collection.waitForURL(stageURL('going'));
    assert.ok(await collection.getByText('No events marked Going.', {exact: false}).isVisible());
    assert.equal(await rows.count(), 0, 'A stage change removes the old match on return');
    await focusedStage();
    if (process.env.INTEREST_STAGE_SCREENSHOTS) {
      const desktop = await browser.newContext({viewport: {width: 1280, height: 900}, reducedMotion: 'reduce'});
      await desktop.addCookies(cookie(process.env.SAVED_OTHER_TOKEN));
      const desktopPage = await desktop.newPage();
      await desktopPage.goto(base + '/me/interests?stage=going');
      await desktopPage.evaluate(() => document.fonts.ready);
      await desktopPage.screenshot({path: path.join(process.env.INTEREST_STAGE_SCREENSHOTS, 'going-empty-desktop.png')});
      await desktop.addCookies(cookie(process.env.SAVED_FIXTURE_TOKEN));
      await desktopPage.goto(base + '/me/interests');
      await desktopPage.evaluate(() => document.fonts.ready);
      await desktopPage.screenshot({path: path.join(process.env.INTEREST_STAGE_SCREENSHOTS, 'all-desktop.png')});
      await desktop.close();
    }

    const native = await browser.newContext({javaScriptEnabled: false, viewport: {width: 320, height: 568}, reducedMotion: 'reduce'});
    await native.addCookies(cookie(process.env.SAVED_OTHER_TOKEN));
    const nativePage = await native.newPage();
    await nativePage.route('**/me/interests*', enlargeDocument);
    await nativePage.goto(base + '/me/interests?stage=going');
    const nativeFilters = nativePage.getByRole('navigation', {name: 'Filter event interest'});
    await nativeFilters.getByRole('link', {name: 'Interested', exact: true}).click();
    await nativePage.waitForURL(stageURL('interested'));
    await nativePage.evaluate(() => document.fonts.ready);
    assert.equal(await nativeFilters.locator('[aria-current="page"]').textContent(), 'Interested');
    assert.equal(await nativePage.locator('html').evaluate(node => getComputedStyle(node).fontSize), '32px');
    assert.ok(await clearsOverlays(nativeFilters.locator('[aria-current="page"]')), await nativeFilters.locator('[aria-current="page"]').evaluate(node => {
      const box = node.getBoundingClientRect();
      const hit = document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2);
      return JSON.stringify({href: location.href, scrollY, box, hit: hit?.outerHTML.slice(0, 160)});
    }));
    assert.equal(await nativePage.locator('#event-list .event-link').textContent(), bobPlan.event.name);
    await nativePage.locator('#event-list .event-link').click();
    await nativePage.waitForURL('**/events/**');
    const returnLink = nativePage.getByRole('link', {name: 'Back to Interests'});
    assert.equal(await returnLink.getAttribute('href'), '/me/interests?stage=interested#interest-stage-interested');
    await returnLink.click();
    await nativePage.waitForURL(stageURL('interested'));
    await nativePage.evaluate(() => document.fonts.ready);
    assert.ok(await clearsOverlays(nativeFilters.locator('[aria-current="page"]')), 'Native event return lands at the active filter');
    await nativeFilters.getByRole('link', {name: 'Went', exact: true}).click();
    await nativePage.waitForURL(stageURL('went'));
    assert.ok(await nativePage.getByText('No events marked Went.', {exact: false}).isVisible());
    await nativePage.getByRole('link', {name: 'See all interests'}).click();
    await nativePage.waitForURL(stageURL(null));
    assert.equal(await nativeFilters.locator('[aria-current="page"]').textContent(), 'All');

    const me = await (await other.request.get(base + '/api/v1/me')).json();
    const extra = await other.request.put(base + '/api/v1/me/event-interests/' + id, {
      headers: {'X-CSRF-Token': me.csrf_token}, data: {visibility: 'private'},
    });
    assert.equal(extra.status(), 201);
    await nativePage.goto(base + '/me/interests?stage=interested&limit=1');
    await nativePage.getByRole('link', {name: 'More events', exact: true}).click();
    await nativePage.waitForURL(url => stageURL('interested')(url) && url.searchParams.has('cursor'));
    assert.equal(new URL(nativePage.url()).hash, '#interest-stage-interested');
    const cursorPage = new URL(nativePage.url()).search;
    await nativePage.locator('#event-list .event-link').click();
    await nativePage.waitForURL('**/events/**');
    const paginatedReturn = nativePage.getByRole('link', {name: 'Back to Interests'});
    assert.equal(await paginatedReturn.getAttribute('href'), '/me/interests' + cursorPage + '#interest-stage-interested');
    await paginatedReturn.click();
    await nativePage.waitForURL(url => url.pathname === '/me/interests' && url.search === cursorPage);
    await nativePage.getByRole('link', {name: 'Back to newest interest'}).click();
    await nativePage.waitForURL(url => stageURL('interested')(url) && !url.searchParams.has('cursor'));
    await nativePage.evaluate(() => document.fonts.ready);
    assert.ok(await clearsOverlays(nativeFilters.locator('[aria-current="page"]')),
      'Returning to the newest page lands at the selected filter without JavaScript');
    console.log('Same-night privacy and Interests stage filters passed');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
