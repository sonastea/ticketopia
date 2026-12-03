// Isolated SQL/provider fixtures with production auth and CSRF. See docs/event-interest.md.
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const base = process.env.SAVED_BASE_URL;
const out = path.resolve(__dirname, '../.impeccable/review');
const report = { checks: [], screenshots: [], accessibility: [], consoleErrors: [] };
const check = (name, result) => { assert.ok(result, name); report.checks.push(name); };
fs.mkdirSync(out, { recursive: true });

(async () => {
  const browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_EXECUTABLE });
  try {
    const owner = await browser.newContext({ viewport: { width: 1440, height: 1000 }, reducedMotion: 'reduce' });
    await owner.addCookies([{ name: 'ticketopia_session', value: process.env.SAVED_FIXTURE_TOKEN, url: base }]);
    const page = await owner.newPage();
    page.on('pageerror', error => report.consoleErrors.push(error.message));
    const guest = await browser.newContext();
    const other = await browser.newContext();
    await other.addCookies([{ name: 'ticketopia_session', value: process.env.SAVED_OTHER_TOKEN, url: base }]);
    const me = await (await owner.request.get(base + '/api/v1/me')).json();
    const otherMe = await (await other.request.get(base + '/api/v1/me')).json();
    const id = 'ticketmaster:Browser_0';
    const set = async (context, csrf, eventID, data = {}) => {
      const response = await context.request.put(base + '/api/v1/me/event-interests/' + eventID, { data, headers: { 'X-CSRF-Token': csrf } });
      check('Authenticated PUT ' + eventID, response.ok()); return response.json();
    };
    const list = async () => (await owner.request.get(base + '/api/v1/me/event-interests')).json();
    const participants = async () => (await guest.request.get(base + '/api/v1/events/' + id + '/interested-users')).json();
    const capture = async (name, width, zoom = false) => {
      if (process.env.PARTICIPATION_SKIP_CAPTURES === 'true') return;
      await page.setViewportSize({ width, height: 1000 });
      await page.evaluate(async zoom => { document.documentElement.style.fontSize = zoom ? '200%' : ''; await document.fonts.ready; scrollTo(0, 0); }, zoom);
      check('No overflow: ' + name, await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      check('44px interest targets: ' + name, await page.locator('.interest-button:visible').evaluateAll(buttons => buttons.every(button => button.getBoundingClientRect().height >= 44)));
      check('Open editors sit below the aggregate, not beside it: ' + name, await page.locator('[data-interest-privacy][open]').evaluateAll(editors => editors.every(editor => editor.getBoundingClientRect().top >= editor.parentElement.querySelector('[data-interest-count]').getBoundingClientRect().bottom)));
      const file = path.join(out, name + '.png'); await page.screenshot({ path: file, fullPage: true }); report.screenshots.push(file);
      if (process.env.AXE_SCRIPT) {
        await page.addScriptTag({ path: process.env.AXE_SCRIPT });
        const violations = await page.evaluate(async () => (await axe.run(document, { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa'] } })).violations);
        report.accessibility.push({ name, violations }); check('Accessibility: ' + name, !violations.length);
      }
    };
    await page.goto(base + '/me/interests');
    check('Own empty interest and private category preferences remain distinct', await page.getByRole('heading', { name: 'Events', exact: true }).count() === 1 && await page.getByRole('button', { name: 'Save categories' }).count() === 0 );
    await page.getByRole('link', { name: 'Choose event categories', exact: true }).click();
    check('Category preferences open in Preferences', new URL(page.url()).pathname === '/me/preferences' && await page.getByRole('button', { name: 'Save categories' }).count() === 1);
    await page.goto(base + process.env.SAVED_SEARCH_PATH);
    await page.locator('.event-link').first().click();
    // The Your plans shortcut's status: '' while hidden, else its visible stage.
    const plansStatus = scope => scope.locator('[data-plans-status]').evaluate(node => node.hidden ? '' : node.lastChild.textContent);
    const context = page.locator('[data-context-id="' + id + '"]');
    await context.waitFor();
    check('Secondary participation is directly available', await context.locator('.interest-button').isVisible());
    check('New choices visibly disclose Private', await context.locator('.interest-button').innerText() === 'Interested · Private');
    check('Accessible action name includes its visible label', (await context.locator('.interest-button').getAttribute('aria-label')).includes(await context.locator('.interest-button').innerText()));
    check('Your plans names no choice before one is made', await plansStatus(context) === '');
    let release; let started;
    const pending = new Promise(resolve => { release = resolve; });
    const observed = new Promise(resolve => { started = resolve; });
    await page.route('**/interests/' + id, async route => { started(); await pending; await route.fulfill({ status: 503, contentType: 'application/problem+json', body: JSON.stringify({ detail: 'Interest is temporarily unavailable. Try again.' }) }); });
    await context.locator('.interest-button').click(); await observed;
    check('Pending action and visibility controls stay synchronized', await page.locator('[data-interest-form][aria-busy="true"]').count() === 2);
    release();
    await context.getByRole('alert').filter({ hasText: 'temporarily unavailable' }).waitFor();
    check('Failed writes retain choice and allow retry', await context.locator('.interest-button').getAttribute('aria-pressed') === 'false' && await context.locator('.interest-button').isEnabled() && !(await list()).items.length);
    check('Only one actionable error is visible', await page.locator('[data-interest-feedback]:visible').count() === 1);
    check('A failed write never shows an unconfirmed plan', await plansStatus(context) === '');
    await capture('interest-error-desktop', 1440);
    await context.getByRole('button', { name: 'Dismiss', exact: true }).click();
    check('Dismissing errors clears them and returns focus to the action', await page.locator('[data-interest-feedback]:visible').count() === 0 && await context.locator('.interest-button').evaluate(node => node === document.activeElement));
    await context.locator('.interest-button').click();
    await context.getByRole('alert').filter({ hasText: 'temporarily unavailable' }).waitFor();
    await page.unroute('**/interests/' + id);
    await context.locator('.interest-button').click();
    await page.waitForFunction(() => [...document.querySelectorAll('.interest-button')].filter(button => button.getAttribute('aria-pressed') === 'true').length === 1);
    check('Selected state synchronizes independently of count', await page.locator('[data-interest-count="' + id + '"]').first().innerText() === '1 person interested');
    check('Success updates controls without lingering feedback', await page.locator('[data-interest-feedback]:visible').count() === 0);
    check('Your plans names the confirmed choice without a reload', await plansStatus(context) === 'Interested');
    check('The shortcut is announced as "Your plans, Interested"', await context.getByRole('link', { name: /^Your plans\s*,\s*Interested$/ }).count() === 1);
    check('Privacy has one state label and a closed editor', await context.locator('[data-interest-privacy]').evaluate(node => !node.open) && await context.locator('summary').filter({ hasText: 'Change visibility' }).count() === 1 && !await context.getByText('Interest visibility:').count());
    check('Aggregate number is emphasized separately', await context.locator('[data-interest-count] strong').innerText() === '1');
    check('Private choice has no public participant identity', !(await participants()).items.length);
    const save = await owner.request.put(base + '/api/v1/me/saved-events/' + id, { headers: { 'X-CSRF-Token': me.csrf_token } });
    check('Saving remains independent', save.ok() && (await list()).items.length === 1);
    const privacy = context.locator('[data-interest-privacy]');
    await privacy.locator('summary').click(); await privacy.locator('select').selectOption('public');
    check('Only one visibility editor opens at a time', await page.locator('[data-interest-privacy][open]').count() === 1);
    // A failed edit keeps the unsaved selection available without duplicating errors.
    await page.route('**/interests/' + id, route => route.fulfill({ status: 503, contentType: 'application/problem+json', body: JSON.stringify({ detail: 'Visibility could not be saved. Try again.' }) }));
    await privacy.getByRole('button', { name: 'Save visibility' }).click();
    await privacy.getByRole('alert').waitFor();
    check('Failed visibility edits remain open with the last confirmed action', await privacy.evaluate(node => node.open) && await privacy.locator('select').inputValue() === 'public' && await context.locator('.interest-button').innerText() === 'Interested · Private');
    await context.locator('.interest-button').click();
    await context.locator('.event-action-group [data-interest-feedback]:visible').waitFor();
    check('A new failed action replaces the previous error instead of accumulating', await page.locator('[data-interest-feedback]:visible').count() === 1 && !await privacy.locator('[data-interest-feedback]').isVisible());
    await page.unroute('**/interests/' + id);
    await privacy.getByRole('button', { name: 'Save visibility' }).click();
    await page.waitForFunction(() => document.querySelector('[data-context-id] .interest-button span')?.textContent === 'Interested · Public');
    check('Saving visibility closes the editor and returns focus to its summary', await privacy.evaluate(node => !node.open && node.querySelector('summary') === document.activeElement));
    check('Success clears old errors throughout the page', await page.locator('[data-interest-feedback]:visible').count() === 0);
    check('Explicit public visibility discloses only public projection', (await participants()).items[0].profile.id === process.env.SAVED_FIXTURE_ID && !JSON.stringify(await participants()).includes(me.item.email));
    await context.getByRole('link', { name: 'Recommendations', exact: true }).click();
    await context.locator('[data-public-participants] a[href="/users/' + process.env.SAVED_FIXTURE_ID + '"]').waitFor();
    check('Public participants are reachable in event community section', true);
    await set(other, otherMe.csrf_token, id);
    const count = await (await guest.request.get(base + '/api/v1/events/' + id + '/interest')).json();
    check('Public count includes private interest without identities', count.count === 2 && Object.keys(count).length === 1 && (await participants()).items.length === 1);
    await set(other, otherMe.csrf_token, id, { visibility: 'public' });
    await set(owner, me.csrf_token, 'ticketmaster:Browser_2', { visibility: 'private' });
    const ownFirstPage = await (await owner.request.get(base + '/api/v1/me/event-interests?limit=1')).json();
    const origin = '/me/interests?limit=1&cursor=' + encodeURIComponent(ownFirstPage.next_cursor);
    await page.goto(base + '/events/' + id + '/interested-users?limit=1&return_to=' + encodeURIComponent(origin));
    await page.getByRole('link', { name: 'More public participants' }).click();
    check('Participant pagination retains the originating collection cursor', new URL(page.url()).searchParams.get('return_to') === origin);
    await page.getByRole('link', { name: 'Back to Recommendations' }).click();
    check('Participant Back to event restores collection return context', new URL(page.url()).searchParams.get('return_to') === origin);
    await page.getByRole('link', { name: 'Back to Interests' }).click();
    check('Return to original interest page works after participant pagination', new URL(page.url()).pathname + new URL(page.url()).search === origin);
    await owner.request.delete(base + '/api/v1/me/event-interests/ticketmaster:Browser_2', { headers: { 'X-CSRF-Token': me.csrf_token } });
    await set(other, otherMe.csrf_token, id, { visibility: 'private' });
    await page.goto(base + process.env.SAVED_SEARCH_PATH + '&selected_event=' + encodeURIComponent(id) + '&section=community');
    await owner.request.patch(base + '/api/v1/me/profile', { data: { interest_visibility: 'public' }, headers: { 'X-CSRF-Token': me.csrf_token } });
    const fresh = await set(owner, me.csrf_token, 'ticketmaster:Browser_1');
    check('Profile default applies to new choices', fresh.visibility === 'public');
    await context.locator('[data-interest-privacy] summary').click();
    await context.locator('[data-interest-privacy] select').selectOption('private');
    await context.getByRole('button', { name: 'Save visibility' }).click();
    await page.locator('[data-interest-status]').filter({ hasText: 'Interest saved as private.' }).waitFor({ state: 'attached' });
    await page.waitForFunction(() => !document.querySelector('[data-public-participants] a'));
    check('Enhanced action name still includes its visible label', (await context.locator('.interest-button').getAttribute('aria-label')).includes(await context.locator('.interest-button').innerText()));
    check('A visibility change keeps the Your plans stage', await plansStatus(context) === 'Interested');
    check('Privacy revocation removes identity from the current community panel', !(await participants()).items.length);
    const publicPage = await guest.newPage(); await publicPage.goto(base + '/users/' + process.env.SAVED_FIXTURE_ID);
    check('Public profile includes only public event interest', !await publicPage.getByRole('link', { name: 'A good night in the city', exact: true }).count() && await publicPage.locator('.public-interest-list li').count() === 1);
    await page.goto(base + '/me/interests?limit=1');
    check('Own interest collection is paginated', await page.locator('.event-row').count() === 1 && await page.getByRole('link', { name: 'More interested events' }).count() === 1);
    await page.getByRole('link', { name: 'More interested events' }).click();
    await page.locator('.event-link').click();
    check('Event retains interest collection return cursor', await page.getByRole('link', { name: 'Back to Interests' }).count() === 1);
    await page.getByRole('link', { name: 'Questions & tips', exact: true }).click();
    await page.locator('[data-event-section-region][data-section="discussion"]:not([aria-busy])').waitFor();
    check('A section switch re-renders Your plans with the current stage', await plansStatus(page.locator('.event-primary-actions')) === 'Interested');
    await page.getByRole('link', { name: 'Back to Interests' }).click();
    await page.waitForFunction(() => document.querySelector('.event-link') === document.activeElement);
    check('Interest collection return restores focused event across sections', true);
    check('Collection removal names its privacy state', /^Remove interest · (Private|Public)$/.test(await page.locator('.interest-button').innerText()));
    await page.locator('.interest-button').click();
    await page.waitForLoadState('networkidle');
    check('Removing interest does not remove bookmark', (await owner.request.get(base + '/api/v1/me/saved-events/' + id)).status() === 200);
    // Restore the private choice and inspect the complete event UI once at all sizes.
    await set(owner, me.csrf_token, id, { visibility: 'private' });
    await page.goto(base + '/events/' + id + '?section=community');
    // A section read that began before a confirmed change must not restore the
    // old plan: hold a fragment the server rendered while still Interested.
    let releaseSection; const sectionHeld = new Promise(resolve => { releaseSection = resolve; });
    let sectionRead; const sectionStarted = new Promise(resolve => { sectionRead = resolve; });
    let held = false;
    // Overview's link is canonical (/events/{id}); match the section read by path and header.
    const overviewRead = url => url.pathname === '/events/' + id && !url.searchParams.has('section');
    await page.route(overviewRead, async route => {
      if (held || !route.request().headers()['x-ticketopia-section']) return route.continue();
      held = true;
      const stale = await route.fetch(); sectionRead(); await sectionHeld;
      await route.fulfill({ response: stale });
    });
    await page.getByRole('link', { name: 'Overview', exact: true }).click();
    await Promise.race([sectionStarted, new Promise((_, reject) => setTimeout(() => reject(new Error('Overview section read was not intercepted')), 10000))]);
    await page.locator('.event-participation .interest-button').click();
    await page.waitForFunction(() => document.querySelector('.event-participation .interest-button').getAttribute('aria-pressed') === 'false');
    releaseSection();
    await page.locator('[data-event-section-region][data-section="overview"]:not([aria-busy])').waitFor();
    check('A section read older than a confirmed change does not restore the old plan',
      await plansStatus(page.locator('.event-primary-actions')) === '' && await page.locator('.event-participation .interest-button').getAttribute('aria-pressed') === 'false');
    await page.unroute(overviewRead);
    await set(owner, me.csrf_token, id, { visibility: 'private' });
    await page.goto(base + '/events/' + id + '?section=community');
    // Another tab may switch accounts while this one is hidden: the stage is
    // withheld until a fresh read confirms the viewer on return.
    const tabVisibility = hidden => page.evaluate(hidden => {
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
      document.dispatchEvent(new Event('visibilitychange'));
    }, hidden);
    await tabVisibility(true);
    check('A hidden tab withholds the Your plans stage', await plansStatus(page.locator('.event-primary-actions')) === '');
    await tabVisibility(false);
    await page.waitForFunction(() => !document.querySelector('[data-plans-status]').hidden);
    check('Returning rechecks and restores the confirmed stage', await plansStatus(page.locator('.event-primary-actions')) === 'Interested');
    // A write confirmed while hidden (nothing showing when the tab hid) must
    // not reveal the stage until the foreground recheck.
    const pressed = value => page.waitForFunction(value => document.querySelector('.event-participation .interest-button').getAttribute('aria-pressed') === value, value);
    await tabVisibility(true);
    await page.locator('.event-participation .interest-button').click(); await pressed('false');
    await page.locator('.event-participation .interest-button').click(); await pressed('true');
    check('A write confirmed in a hidden tab does not reveal the stage', await plansStatus(page.locator('.event-primary-actions')) === '');
    await tabVisibility(false);
    await page.waitForFunction(() => !document.querySelector('[data-plans-status]').hidden);
    check('The foreground recheck then shows the confirmed stage', await plansStatus(page.locator('.event-primary-actions')) === 'Interested');
    await set(owner, me.csrf_token, id, { visibility: 'private' });
    // A preview read that lands after the tab hid is withheld the same way.
    await page.goto(base + process.env.SAVED_SEARCH_PATH);
    let releasePreview; const previewHeld = new Promise(resolve => { releasePreview = resolve; });
    let previewRead; const previewStarted = new Promise(resolve => { previewRead = resolve; });
    let previewTaken = false;
    const previewURL = url => decodeURIComponent(url.pathname) === '/events/' + id && url.searchParams.has('return_to');
    await page.route(previewURL, async route => {
      if (previewTaken) return route.continue();
      previewTaken = true;
      const response = await route.fetch(); previewRead(); await previewHeld;
      await route.fulfill({ response });
    });
    await page.locator('.event-link[data-id="' + id + '"]').first().click();
    await Promise.race([previewStarted, new Promise((_, reject) => setTimeout(() => reject(new Error('Preview read was not intercepted')), 10000))]);
    await tabVisibility(true);
    releasePreview();
    await page.locator('#event-context [data-context-id="' + id + '"]').waitFor();
    check('A preview that arrives in a hidden tab withholds the stage', await plansStatus(page.locator('#event-context .event-primary-actions')) === '');
    await tabVisibility(false);
    await page.waitForFunction(() => !document.querySelector('#event-context [data-plans-status]').hidden);
    check('Returning rechecks the preview and shows the confirmed stage', await plansStatus(page.locator('#event-context .event-primary-actions')) === 'Interested');
    // The read can also span a hide and land after the tab is back: its stage
    // must never show before a fresh foreground read starts.
    await page.goto(base + process.env.SAVED_SEARCH_PATH);
    let releaseLate; const lateHeld = new Promise(resolve => { releaseLate = resolve; });
    let lateRead; const lateStarted = new Promise(resolve => { lateRead = resolve; });
    previewTaken = false;
    await page.unroute(previewURL);
    await page.route(previewURL, async route => {
      if (previewTaken) return route.continue();
      previewTaken = true;
      const response = await route.fetch(); lateRead(); await lateHeld;
      await route.fulfill({ response });
    });
    await page.locator('.event-link[data-id="' + id + '"]').first().click();
    await Promise.race([lateStarted, new Promise((_, reject) => setTimeout(() => reject(new Error('Late preview read was not intercepted')), 10000))]);
    await tabVisibility(true);
    await tabVisibility(false);
    await page.evaluate(() => {
      window.recheckStarted = false; window.staleShown = false;
      const fetch = window.fetch;
      window.fetch = (input, init) => {
        if (new Headers(init?.headers).has('X-Ticketopia-Section')) window.recheckStarted = true;
        return fetch(input, init);
      };
      new MutationObserver(() => {
        const chip = document.querySelector('#event-context [data-plans-status]');
        if (chip && !chip.hidden && !window.recheckStarted) window.staleShown = true;
      }).observe(document.getElementById('event-context'), { subtree: true, childList: true, attributes: true });
    });
    releaseLate();
    await page.waitForFunction(() => { const chip = document.querySelector('#event-context [data-plans-status]'); return chip && !chip.hidden; });
    check('A preview read that spanned a hide never shows its stage before a fresh read',
      await page.evaluate(() => window.recheckStarted && !window.staleShown) && await plansStatus(page.locator('#event-context .event-primary-actions')) === 'Interested');
    await page.unroute(previewURL);
    // So can an interest write: starting from no choice, its confirmed response
    // spans a hide and lands after the return.
    await owner.request.delete(base + '/api/v1/me/event-interests/' + id, { headers: { 'X-CSRF-Token': me.csrf_token } });
    await page.goto(base + '/events/' + id);
    let releaseWrite; const writeHeld = new Promise(resolve => { releaseWrite = resolve; });
    let writeRead; const writeStarted = new Promise(resolve => { writeRead = resolve; });
    await page.route('**/interests/' + id, async route => {
      if (route.request().method() !== 'POST') return route.continue();
      const response = await route.fetch(); writeRead(); await writeHeld;
      await route.fulfill({ response });
    });
    await page.locator('.event-participation .interest-button').click();
    await Promise.race([writeStarted, new Promise((_, reject) => setTimeout(() => reject(new Error('Interest write was not intercepted')), 10000))]);
    await tabVisibility(true);
    await tabVisibility(false);
    await page.evaluate(() => {
      window.recheckStarted = false; window.staleShown = false;
      const fetch = window.fetch;
      window.fetch = (input, init) => {
        if (new Headers(init?.headers).has('X-Ticketopia-Section')) window.recheckStarted = true;
        return fetch(input, init);
      };
      new MutationObserver(() => {
        const chip = document.querySelector('.event-primary-actions [data-plans-status]');
        if (chip && !chip.hidden && !window.recheckStarted) window.staleShown = true;
      }).observe(document.querySelector('[data-event-shell]'), { subtree: true, childList: true, attributes: true });
    });
    releaseWrite();
    await page.waitForFunction(() => { const chip = document.querySelector('.event-primary-actions [data-plans-status]'); return chip && !chip.hidden; });
    check('A write that spanned a hide never shows its stage before a fresh read',
      await page.evaluate(() => window.recheckStarted && !window.staleShown) && await plansStatus(page.locator('.event-primary-actions')) === 'Interested');
    await page.unroute('**/interests/' + id);
    await set(owner, me.csrf_token, id, { visibility: 'private' });
    // An event page opened in a background tab never sees a hide: its first
    // showing must recheck before revealing the server-rendered stage.
    const background = await page.context().newPage();
    await background.addInitScript(() => {
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
      Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' });
    });
    await background.goto(base + '/events/' + id);
    check('A page loaded in a background tab withholds the stage', await plansStatus(background.locator('.event-primary-actions')) === '');
    await background.evaluate(() => {
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => false });
      Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'visible' });
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await background.waitForFunction(() => !document.querySelector('[data-plans-status]').hidden);
    check('Its first showing rechecks and shows the confirmed stage', await plansStatus(background.locator('.event-primary-actions')) === 'Interested');
    await background.close();
    await page.goto(base + '/events/' + id + '?section=community');
    await capture('interest-event-compact-desktop', 1440);
    await capture('interest-event-compact-mobile', 390);
    await page.locator('[data-interest-privacy] summary').click();
    await capture('interest-event-desktop', 1440);
    await capture('interest-event-tablet', 1024);
    await capture('interest-event-mobile', 390);
    await capture('interest-event-320', 320);
    await capture('interest-event-200-text', 390, true);
    await page.evaluate(() => { document.documentElement.style.fontSize = ''; });
    await page.setViewportSize({ width: 1440, height: 1000 });
    await page.goto(base + '/me/interests'); await capture('interest-collection-desktop', 1440); await capture('interest-collection-mobile', 390);
    // Native form writes do not use JavaScript and return to the same event.
    const native = await browser.newContext({ javaScriptEnabled: false });
    await native.addCookies([{ name: 'ticketopia_session', value: process.env.SAVED_FIXTURE_TOKEN, url: base }]);
    const nativePage = await native.newPage(); await nativePage.goto(base + '/events/' + id);
    await nativePage.locator('.interest-button').click();
    check('Native remove returns to event', nativePage.url() === base + '/events/' + id && await nativePage.locator('.interest-button').getAttribute('aria-pressed') === 'false');
    await nativePage.locator('.interest-button').click();
    check('Native new choice discloses the public account default', await nativePage.locator('.interest-button').innerText() === 'Interested · Public');
    await nativePage.locator('[data-interest-privacy] summary').click();
    await nativePage.locator('[data-interest-privacy] select').selectOption('private');
    await nativePage.getByRole('button', { name: 'Save visibility' }).click();
    check('Native visibility change returns with a compact confirmed control', await nativePage.locator('.interest-button').innerText() === 'Interested · Private' && await nativePage.locator('[data-interest-privacy]').evaluate(node => !node.open));
    const sourceFree = await owner.request.get(process.env.SAVED_FALLBACK_URL + '/events/' + id);
    check('Interest metadata survives provider/cache loss', sourceFree.status() === 200 && (await sourceFree.text()).includes('Showing last-known details'));
    await publicPage.goto(process.env.SAVED_DISABLED_URL + '/events/' + id);
    check('Disabled accounts explain participation without inert actions', !await publicPage.locator('[data-interest-count], .interest-button').count() && await publicPage.getByText('Saving and Interested require accounts to be enabled.').isVisible());
    const unauthorized = await guest.request.put(base + '/api/v1/me/event-interests/' + id, { data: {} });
    check('Guest writes rejected', unauthorized.status() === 401);
    check('No browser runtime errors', report.consoleErrors.length === 0);
  } finally {
    await browser.close();
    fs.writeFileSync(path.join(out, 'interest-checks.json'), JSON.stringify(report, null, 2));
  }
  console.log(JSON.stringify({ checks: report.checks.length, accessibility: report.accessibility.length, screenshots: report.screenshots.length }));
})().catch(error => { console.error(error); process.exitCode = 1; });
