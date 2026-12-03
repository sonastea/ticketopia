// Public production routes backed by an isolated SQL catalog, with no provider key.
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const base = process.env.HISTORY_BASE_URL;
const out = process.env.HISTORY_REVIEW_DIR;
const report = { checks: [], accessibility: [], consoleErrors: [] };
const check = (name, ok) => { assert.ok(ok, name); report.checks.push(name); };
// Disclosures grow open over 200ms; wait for content to show rather than sampling at once.
const shown = locator => locator.waitFor({ state: 'visible', timeout: 3000 }).then(() => true, () => false);
const query = city => '/?city=' + city + '&country=DE&start_date=2026-10-08&end_date=2026-10-10&limit=3';

(async () => {
  const browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_EXECUTABLE });
  try {
    // Its page routes preview and section reads, so block the service worker
    // (docs/ui-components.md): requests through it are out of page.route's reach.
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, serviceWorkers: 'block' });
    const page = await context.newPage();
    page.on('pageerror', error => report.consoleErrors.push(error.message));
    const capture = async (name, width, enlarged = false) => {
      await page.setViewportSize({ width, height: 1000 });
      await page.evaluate(async enlarged => {
        document.documentElement.style.fontSize = enlarged ? '200%' : '';
        await document.fonts.ready;
      }, enlarged);
      check(name + ': no horizontal overflow', await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      if (out) { fs.mkdirSync(out, { recursive: true }); await page.screenshot({ path: path.join(out, 'history-' + name + '.png'), fullPage: true }); }
      if (process.env.AXE_SCRIPT) {
        await page.addScriptTag({ path: process.env.AXE_SCRIPT });
        const scan = await page.evaluate(() => axe.run(document, { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21aa'] } }));
        report.accessibility.push({ name, violations: scan.violations.map(v => v.id) });
        check(name + ': axe clean', scan.violations.length === 0);
      }
    };
    await page.goto(base + query('Berlin'));
    check('Discover works without provider key', await page.locator('#event-list > .event-row').count() === 3);
    check('Complete collection shown', await page.locator('[data-coverage="complete"]').first().isVisible());
    await page.getByRole('link', { name: 'Load more events' }).click();
    await page.waitForFunction(() => document.querySelectorAll('#event-list > .event-row').length === 6);
    await page.getByRole('link', { name: 'Load more events' }).click();
    await page.waitForFunction(() => document.querySelectorAll('#event-list > .event-row').length === 7);
    check('SQL load more has no duplicates', await page.locator('#event-list > .event-row').evaluateAll(nodes => new Set(nodes.map(n => n.dataset.eventId)).size === nodes.length));
    // A page continuing the last calendar stretch doesn't repeat its agenda heading.
    check('Load more keeps one agenda heading per stretch', await page.locator('#event-list > .event-group').evaluateAll(nodes => new Set(nodes.map(n => n.dataset.eventGroup)).size === nodes.length));
    // Loaded pages live in the URL as through=, written once htmx settles.
    const rows = () => page.locator('#event-list > .event-row').evaluateAll(nodes => nodes.map(n => n.dataset.eventId));
    const synced = () => page.waitForFunction(() => new URL(location.href).searchParams.get('through') === document.getElementById('pagination').dataset.pageCursor);
    await synced();
    const loaded = await rows();
    await page.reload();
    check('Reload restores every loaded page in order', JSON.stringify(await rows()) === JSON.stringify(loaded));
    // A preview or section response must not overwrite pagination completed
    // after the selection began, including normalized city/date parameters.
    for (const section of [false, true]) {
      await page.goto(base + query('Berlin'));
      if (section) {
        await page.locator('.event-link').first().click();
        await page.waitForFunction(() => new URL(location.href).searchParams.has('selected_event'));
      }
      let release, observed;
      const pending = new Promise(resolve => { release = resolve; });
      const started = new Promise(resolve => { observed = resolve; });
      await page.route('**/events/**', async route => {
        const headers = route.request().headers();
        if (!(section ? headers['x-ticketopia-section'] : headers['x-ticketopia-panel'])) return route.continue();
        observed(); await pending; await route.continue();
      });
      if (section) await page.locator('#event-context [data-event-section="community"]').click();
      else await page.locator('.event-link').first().click();
      await Promise.race([started, new Promise((_, reject) => setTimeout(() => reject(new Error('Held ' + (section ? 'section' : 'preview') + ' read was not intercepted')), 10000))]);
      await page.getByRole('link', { name: 'Load more events' }).click();
      await page.waitForFunction(() => document.querySelectorAll('#event-list > .event-row').length === 6);
      await synced();
      release();
      await page.waitForFunction(section => {
        const url = new URL(location.href);
        return url.searchParams.has('selected_event') && (!section || url.searchParams.get('section') === 'community');
      }, section);
      await synced();
      await page.unroute('**/events/**');
      await page.reload();
      check((section ? 'Section' : 'Preview') + ' pending during Load more retains cursor across reload', (await rows()).length === 6);
    }
    // Closing the preview with Back keeps the rows, so its entry must name them.
    await page.goto(base + query('Berlin'));
    await page.locator('.event-link').first().click();
    await page.waitForFunction(() => new URL(location.href).searchParams.has('selected_event'));
    await page.getByRole('link', { name: 'Load more events' }).click();
    await page.waitForFunction(() => document.querySelectorAll('#event-list > .event-row').length === 6);
    await synced();
    await page.goBack();
    await page.waitForFunction(() => !new URL(location.href).searchParams.has('selected_event'));
    await synced();
    await page.reload();
    check('Back from a preview keeps loaded pages across reload', (await rows()).length === 6);
    // The cursor is bound to the remembered city, so the URL must name it.
    await page.goto(base + '/?start_date=2026-10-08&end_date=2026-10-10&limit=3');
    await page.getByRole('link', { name: 'Load more events' }).click();
    await page.waitForFunction(() => document.querySelectorAll('#event-list > .event-row').length === 6);
    await synced();
    const shared = page.url();
    const otherCity = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
    const otherPage = await otherCity.newPage();
    await otherPage.goto(base + query('Partial'));
    await otherPage.goto(shared);
    check('Restore link opens the same pages for a viewer with another remembered city', JSON.stringify(await otherPage.locator('#event-list > .event-row').evaluateAll(nodes => nodes.map(n => n.dataset.eventId))) === JSON.stringify(await rows()));
    await otherCity.close();
    await page.locator('#filters > summary').click();
    await page.getByLabel('Sort events').selectOption('name_asc');
    await page.getByRole('button', { name: 'Apply filters' }).click();
    check('Native sort survives submission', await page.getByLabel('Sort events').inputValue() === 'name_asc');
    await page.getByLabel('Event, performer, team, or venue', { exact: true }).fill('Band');
    await page.getByRole('button', { name: 'Find events' }).click();
    check('SQL keyword finds catalog without provider', await page.locator('#event-list > .event-row').count() === 3);
    await page.locator('#filters > summary').click();
    // Disclosures animate open: focus lands once the field is shown, and a
    // keyboard step gives it keyboard (focus-visible) modality.
    await page.getByLabel('Sort events').waitFor({ state: 'visible' });
    await page.getByLabel('Sort events').focus();
    await page.keyboard.press('Shift+Tab'); await page.keyboard.press('Tab');
    await page.waitForFunction(() => document.activeElement?.matches('select:focus-visible'), null, { timeout: 3000 }).catch(() => {});
    check('Keyboard focus is outlined', await page.getByLabel('Sort events').evaluate(el => el === document.activeElement && getComputedStyle(el).outlineStyle !== 'none'));
    for (const [name, width, enlarged] of [['desktop',1440,false],['tablet',1024,false],['mobile',390,false],['compact',320,false],['enlarged',390,true]]) await capture(name,width,enlarged);
    await page.evaluate(() => document.documentElement.style.fontSize = '');
    await page.goto(base + '/events/ticketmaster:browser-Berlin-0?section=overview');
    // History is secondary content behind the native provenance disclosure.
    await page.getByText('Event source & history', { exact: true }).click();
    check('First/last seen on event detail', await shown(page.getByText('First seen', { exact: false })));
    check('Dated date change', await shown(page.getByText('Previously scheduled for 2026-10-08', { exact: false })));
    check('Dated venue change with escaped public name', await shown(page.getByText('Moved from Old <venue>', { exact: false })));
    await capture('detail',390);
    const h = await (await context.request.get(base + '/api/v1/events/ticketmaster:browser-Berlin-0/history?limit=1')).json();
    check('API and HTML share changes', h.changes.length === 2 && h.changes.some(c => c.kind === 'venue'));
    for (const [city,status,title] of [['Partial','partial','Partial coverage'],['Older','stale',/Showing last-known results|Older results while collection catches up/],['Unknown','not_collected',"Events haven't been collected yet"],['Empty','complete','No events found for these filters']]) {
      const response = await page.goto(base + query(city));
      check(city + ': usable response', response.status() === 200);
      check(city + ': coverage state', await page.locator('[data-coverage="' + status + '"]').first().isVisible());
      const disclosure = page.locator('details[data-coverage="' + status + '"]');
      if (await disclosure.count()) {
        check(city + ': visible coverage summary', await disclosure.locator('summary').isVisible());
        await disclosure.locator('summary').click();
      }
      check(city + ': honest state copy', await shown(page.getByText(title, { exact: false }).first()));
    }
    const native = await browser.newContext({ javaScriptEnabled: false, viewport: { width: 390, height: 1000 } });
    const nativePage = await native.newPage();
    await nativePage.goto(base + query('Berlin'));
    await nativePage.getByRole('link', { name: 'Load more events' }).click();
    check('No-JavaScript pagination', await nativePage.locator('#event-list > .event-row').count() === 3 && nativePage.url().includes('cursor='));
    await native.close();
    check('No browser runtime errors', report.consoleErrors.length === 0);
    if (out) fs.writeFileSync(path.join(out,'history-checks.json'),JSON.stringify(report,null,2));
    console.log(JSON.stringify(report,null,2));
    await context.close();
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
