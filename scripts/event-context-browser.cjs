// Read-only production-template fixtures; run scripts/css-preview first.
// Writes below are intercepted: no account, provider or email mutation occurs.
const playwright = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const base = process.env.CSS_BASE_URL || 'http://127.0.0.1:18088';
const out = process.env.CSS_SCREENSHOT_DIR;
const report = {checks: [], screenshots: [], accessibility: [], errors: []};
const check = (name, value) => {assert.ok(value, name); report.checks.push(name);};

(async () => {
  const engine = process.env.BROWSER_ENGINE || 'chromium';
  const browser = await playwright[engine].launch({headless: true, executablePath: engine === 'chromium' ? process.env.CHROMIUM_EXECUTABLE : undefined});
  try {
     const page = await browser.newPage();
     let documents = 0;
     page.on('request', request => {if (request.isNavigationRequest() && request.frame() === page.mainFrame()) documents++;});
    page.on('pageerror', error => report.errors.push(error.message));
    const panel = page.locator('#event-context');
    const settled = () => page.waitForFunction(() => document.querySelector('#event-context .context-heading') && !document.querySelector('#event-context').hasAttribute('aria-busy') && !document.querySelector('[data-event-section-region][aria-busy]'));
    for (const [name, width, height, zoom] of [
      ['desktop', 1440, 900, false], ['short-desktop', 1440, 600, false],
      ['wide', 1920, 1080, false], ['tablet', 1024, 900, false],
      ['compact-tablet', 768, 900, false], ['phone', 390, 844, false],
       ['small-phone', 320, 844, false], ['enlarged', 390, 844, true],
       ['enlarged-small', 320, 568, true],
    ]) {
      await page.setViewportSize({width, height});
      await page.goto(base + '/');
      await page.evaluate(async zoom => {document.documentElement.style.fontSize = zoom ? '200%' : ''; await document.fonts.ready;}, zoom);
      const row = page.locator('.event-row').first();
      check(name + ': title and image share Overview', await row.locator('.event-art a').getAttribute('href') === await row.locator('.event-link').getAttribute('href'));
      check(name + ': list ticket is direct', await row.getByRole('link', {name: /Tickets on Ticketmaster/}).isVisible());
      check(name + ': compact activity, no secondary participation', await row.locator('.row-activity a').count() === 2 && !await row.locator('.row-activity p, .interest-form, .reminder-button, details').count());
      check(name + ': empty activity is omitted', !await page.locator('.event-row').nth(1).locator('.row-activity').count());
      check(name + ': artwork is not a second tab stop', await row.locator('.event-art a').getAttribute('tabindex') === '-1');
      await row.locator('.event-link').focus(); await page.keyboard.press('Enter'); await settled();
      check(name + ': default is useful Overview', await panel.getByRole('heading', {name: 'About the event'}).isVisible() && await panel.getByText('Bring photo ID.', {exact: false}).isVisible());
      check(name + ': one section navigation', await panel.locator('.event-section-nav').count() === 1);
      check(name + ': missing artwork leaves room for event details', !await panel.locator('[data-section-body] > .event-image').isVisible());
      check(name + ': one complete compact view', await panel.locator('.open-event').isVisible() === (width >= 992 && !zoom));
      check(name + ': no horizontal overflow', await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      check(name + ': primary and navigation targets are touch sized', await panel.locator('.ticket-link, .save-button, .event-section-nav a').evaluateAll(nodes => nodes.every(n => n.offsetHeight >= 44)));
      if (name === 'phone') {
        check('Phone section links share one row', await panel.locator('.event-section-nav a').evaluateAll(links =>
          links.length === 3 && new Set(links.map(link => link.offsetTop)).size === 1));
        check('Phone keeps Tickets and Save together when both fit', await panel.locator('.ticket-link, .save-button').evaluateAll(actions =>
          actions.length === 2 && Math.abs(actions[0].getBoundingClientRect().top - actions[1].getBoundingClientRect().top) < 5));
      }
      if (zoom) {
        check(name + ': control labels keep words intact', await panel.locator('.context-back > span, .event-section-nav a > span:not(.tab-mark), .ticket-provider').evaluateAll(labels =>
          labels.every(label => {
            const node = label.firstChild;
            if (node?.nodeType !== Node.TEXT_NODE) return false;
            return [...node.textContent.matchAll(/\S+/g)].every(word => {
              const range = document.createRange();
              range.setStart(node, word.index);
              range.setEnd(node, word.index + word[0].length);
              return range.getClientRects().length === 1;
            });
          })));
      }
      await panel.locator('.ticket-link').focus();
      check(name + ': keyboard focus remains visible', await panel.locator('.ticket-link').evaluate(n => getComputedStyle(n).outlineStyle === 'solid'));
      if (await panel.evaluate(n => n.scrollHeight > n.clientHeight && /(auto|scroll)/.test(getComputedStyle(n).overflowY))) {
        // A shortcut inside the scrolling preview must not carry the results list with it.
        // Pointer events go to the view-transition overlay until the preview settles.
        await page.waitForFunction(() => !document.getAnimations().some(a => a.playState === 'running' &&
          (a.effect?.pseudoElement?.startsWith('::view-transition') || document.getElementById('event-context').contains(a.effect?.target))));
        // Reveal it by scrolling only the panel, as a person would, so the click
        // itself needs no automatic scrolling.
        await panel.evaluate(p => {
          const link = p.querySelector('.plans-jump').getBoundingClientRect(), bounds = p.getBoundingClientRect();
          if (link.bottom > bounds.bottom) p.scrollTop += link.bottom - bounds.bottom + 16;
        });
        const documentScroll = await page.evaluate(() => scrollY);
        // A plain mouse click: locator.click() would scroll the page itself first.
        const jump = await panel.getByRole('link', {name: 'Your plans', exact: true}).boundingBox();
        await page.mouse.click(jump.x + jump.width / 2, jump.y + jump.height / 2);
        check(name + ': the plans shortcut scrolls only the preview', await page.evaluate(() => scrollY) === documentScroll &&
          await panel.evaluate(p => {
            const heading = document.getElementById('event-plans');
            const rect = heading.getBoundingClientRect(), bounds = p.getBoundingClientRect();
            return heading === document.activeElement && rect.top >= bounds.top && rect.bottom <= bounds.bottom;
          }));
        await panel.evaluate(p => { p.scrollTop = 0; });
      }
      if (out) {
        fs.mkdirSync(out, {recursive: true});
        const file = path.join(out, 'redesign-' + name + '.png');
        await page.screenshot({path: file, fullPage: true}); report.screenshots.push(file);
      }
      if (process.env.AXE_SCRIPT) {
        // Drops only target-size findings caused by fixed chrome overlap.
        const violations = await require('./axe-scan.cjs')(page, process.env.AXE_SCRIPT);
        report.accessibility.push({name, violations}); check(name + ': automated accessibility ' + JSON.stringify(violations.map(v => [v.id, v.nodes.map(n => n.target.join(' ') + ' :: ' + n.failureSummary.replace(/\s+/g, ' ').slice(0, 240))])), !violations.length);
      }
      const beforeSections = documents;
      await page.evaluate(() => {window.stableEventNodes = [...document.querySelectorAll('#event-context .context-heading, #event-context .ticket-link, #event-context .save-button, #event-context .event-section-nav, #event-context .event-section-nav a, #event-context .event-participation, #event-context .event-provenance')];});
      const stable = () => page.evaluate(() => stableEventNodes.every(n => n.isConnected));
      await panel.getByRole('link', {name: 'Questions & tips', exact: true}).click(); await settled();
      check(name + ': section controls stay mounted and focused', await stable() && await panel.locator('[data-event-section="discussion"]').evaluate(n => n === document.activeElement));
      check(name + ': explicit discussion selection', await panel.locator('.discussion-body').isVisible() && !await panel.getByRole('heading', {name: 'About the event'}).count());
      await panel.getByRole('link', {name: 'Recommendations', exact: true}).click(); await settled();
      check(name + ': recommendations keep public interest distinct', await panel.locator('.recommendation-reason').isVisible() && await panel.getByRole('heading', {name: 'Public participants'}).isVisible());
      await page.goBack(); await settled();
      check(name + ': Back restores named section', new URL(page.url()).searchParams.get('section') === 'discussion');
      await page.goForward(); await settled();
      check(name + ': Forward restores named section', new URL(page.url()).searchParams.get('section') === 'community');
      check(name + ': section/history changes make no document requests', documents === beforeSections && await stable());
      const targetURL = new URL(await panel.locator('[data-save-form] input[name="return_to"]').inputValue(), base);
      const selectionURL = new URL(page.url()); targetURL.searchParams.sort(); selectionURL.searchParams.sort();
      check(name + ': return targets match selection', targetURL.href === selectionURL.href);
      await panel.locator('[data-close-context]').click();
      // On wide screens closing runs inside a view transition; focus returns
      // when its update runs, so wait for it rather than sampling at once.
      const restored = await row.locator('.event-link').evaluate(n => new Promise(resolve => { const t0 = performance.now(); const poll = () => n === document.activeElement ? resolve(true) : performance.now() - t0 > 2000 ? resolve(false) : requestAnimationFrame(poll); poll(); }));
      check(name + ': result and focus restoration', restored && await page.locator('.event-row').count() === 2);
      await page.locator('.event-link').nth(1).click(); await settled();
      check(name + ': long event title is not clipped', await panel.locator('.context-heading h2').evaluate(n => n.scrollWidth <= n.clientWidth && getComputedStyle(n).textOverflow !== 'ellipsis'));
    }

    for (const standalone of [false, true]) {
      await page.setViewportSize({width: 1440, height: 900});
      await page.goto(base + (standalone ? '/events/ticketmaster:CSS_0' : '/?selected_event=ticketmaster%3ACSS_0'));
      await page.evaluate(() => sessionStorage.removeItem('ticketopia-recommendation-draft:css-fixture:ticketmaster:CSS_0'));
      const host = page.locator('[data-event-shell]');
      const region = host.locator('[data-event-section-region]');
      const idle = () => page.waitForFunction(() => !document.querySelector('[data-event-section-region][aria-busy]'));
      const mode = standalone ? 'standalone' : 'Discover';
      const baseline = documents;
      const overviewURL = page.url();
      await page.evaluate(() => {window.stableSectionNodes = [...document.querySelectorAll('[data-shell-facts], .event-primary-actions .ticket-link, .event-primary-actions .save-button, .event-section-nav, .event-section-nav a, .event-participation, .event-provenance')];});
      await host.locator('[data-event-section="discussion"]').click(); await idle();
      await host.locator('[data-event-section="community"]').click(); await idle();
      await page.goBack(); await idle();
      check(mode + ': mounted shell and no document navigation', documents === baseline && await page.evaluate(() => stableSectionNodes.every(n => n.isConnected)));
      await host.locator('[data-event-section="overview"]').click(); await idle();
      check(mode + ': Overview URL returns canonically', page.url() === overviewURL);
      const readingPosition = await page.evaluate(standalone => {
        const panel = document.getElementById('event-context');
        if (standalone) scrollTo(0, 250); else panel.scrollTop = 250;
        return {document: scrollY, panel: panel?.scrollTop || 0};
      }, standalone);
      await host.locator('[data-event-section="discussion"]').evaluate(link => link.click()); await idle();
      await page.goBack(); await idle();
      check(mode + ': Back restores section reading position', await page.evaluate(saved => Math.abs(scrollY - saved.document) <= 2 && Math.abs((document.getElementById('event-context')?.scrollTop || 0) - saved.panel) <= 2, readingPosition));
      let release;
      const gate = new Promise(resolve => {release = resolve;});
      await page.route('**/events/**', async route => {
        if (route.request().headers()['x-ticketopia-section'] && new URL(route.request().url()).searchParams.get('section') === 'discussion') {await gate; await route.fulfill({status: 503, body: 'Unavailable'});}
        else await route.continue();
      });
      await host.locator('[data-event-section="discussion"]').click();
      await host.locator('[data-section-status]').filter({hasText: 'Loading Questions'}).waitFor();
      check(mode + ': loading retains explicitly labeled Overview and URL', await region.getByRole('heading', {name: 'About the event'}).isVisible() && page.url() === overviewURL);
      if (out) {const file = path.join(out, 'sections-loading-' + mode + '.png'); await page.screenshot({path: file, fullPage: true}); report.screenshots.push(file);}
      release(); await host.locator('[data-section-retry]').waitFor(); await idle();
      check(mode + ': failed click keeps content/URL and local recovery', page.url() === overviewURL && await region.getByRole('heading', {name: 'About the event'}).isVisible() && await host.getByRole('link', {name: 'Open Questions & tips'}).isVisible());
      await page.unroute('**/events/**');
      await host.locator('[data-section-retry]').press('Enter'); await idle();
      check(mode + ': Retry commits only confirmed section', new URL(page.url()).searchParams.get('section') === 'discussion');
      await page.waitForFunction(() => document.activeElement?.matches('[data-event-section="discussion"]'));
      check(mode + ': keyboard Retry returns focus to the loaded section link', true);
      await host.locator('[data-event-section="community"]').click(); await idle();
      await page.route('**/events/**', route => route.fulfill({status: 200, contentType: 'text/html', body: '<html><body>Sign in</body></html>'}));
      await page.goBack(); await host.locator('[data-section-retry]').waitFor(); await idle();
      check(mode + ': failed Back never mislabels old recommendations', new URL(page.url()).searchParams.get('section') === 'discussion' && !await region.locator('.recommendation-reason').count() && await host.locator('[data-event-section="discussion"]').getAttribute('aria-current') === 'page');
      await page.unroute('**/events/**');
      let releaseRetry;
      const retryGate = new Promise(resolve => {releaseRetry = resolve;});
      await page.route('**/events/**', async route => {await retryGate; await route.continue();});
      await host.locator('[data-section-retry]').press('Enter');
      check(mode + ': Retry after failed Back does not claim content was retained',
        await host.locator('[data-section-status]').textContent() === 'Loading Questions & tips.');
      await host.locator('.ticket-link').focus();
      releaseRetry(); await idle();
      check(mode + ': Retry leaves focus alone after the reader moves it', await host.locator('.ticket-link').evaluate(link => document.activeElement === link));
      await page.unroute('**/events/**');
      await host.locator('[data-event-section="overview"]').click(); await idle();
      await host.locator('[data-event-section="community"]').click(); await idle();
      const editorTrigger = host.locator('[data-recommendation-editor] > summary');
      check(mode + ': visiting Recommendations does not open an untouched composer',
        !await editorTrigger.evaluate(trigger => trigger.parentElement.open));
      await editorTrigger.scrollIntoViewIfNeeded();
      await editorTrigger.click();
      await host.locator('[data-recommendation-form] .composer-audience').waitFor();
      check(mode + ': recommendation audience stays beside publishing action', await host.locator('[data-recommendation-form] .composer-audience').isVisible());
      const reason = host.locator('[data-recommendation-form] textarea');
      await reason.click();
      await reason.pressSequentially('Retained recommendation draft');
      await host.locator('[data-event-section="overview"]').click(); await idle();
      await host.locator('[data-event-section="community"]').click(); await idle();
      await page.waitForFunction(() =>
        document.querySelector('[data-recommendation-editor][open] textarea')?.value === 'Retained recommendation draft');
      check(mode + ': recommendation draft survives sections', true);
      if (out) {const file = path.join(out, 'sections-' + mode + '.png'); await page.screenshot({path: file, fullPage: true}); report.screenshots.push(file);}
      const noOpHistory = await page.evaluate(() => history.length);
      let fragments = 0;
      const countFragments = request => {if (request.headers()['x-ticketopia-section']) fragments++;};
      page.on('request', countFragments);
      await host.locator('[data-event-section="community"]').click(); await idle();
      check(mode + ': current section is a request/history no-op', fragments === 0 && await page.evaluate(() => history.length) === noOpHistory);
      page.off('request', countFragments);
      await host.locator('[data-event-section="overview"]').click(); await idle();
      let releaseOld;
      const oldGate = new Promise(resolve => {releaseOld = resolve;});
      await page.route('**/events/**', async route => {
        if (new URL(route.request().url()).searchParams.get('section') === 'discussion') {const response = await route.fetch(); await oldGate; await route.fulfill({response});}
        else await route.continue();
      });
      await host.locator('[data-event-section="discussion"]').click();
      await host.locator('[data-event-section="community"]').click(); await idle(); releaseOld();
      await page.unroute('**/events/**', {behavior: 'wait'});
      check(mode + ': obsolete request cannot overwrite rapid selection', new URL(page.url()).searchParams.get('section') === 'community' && await region.getAttribute('data-section') === 'community');
      for (const marker of ['data-event-id', 'data-section', 'data-presentation']) {
        const previousURL = page.url();
        await page.route('**/events/**', async route => {
          const response = await route.fetch();
          const body = (await response.text()).replace(new RegExp(marker + '="[^"]*"'), marker + '="mismatched"');
          await route.fulfill({response, body});
        });
        await host.locator('[data-event-section="overview"]').click(); await host.locator('[data-section-retry]').waitFor(); await idle();
        check(mode + ': rejects mismatched ' + marker + ' before mounting', page.url() === previousURL && await region.getAttribute('data-section') === 'community' && await region.locator('.recommendation-reason').isVisible());
        await page.unroute('**/events/**');
      }
      // Changed sessions are reconciled from server metadata, never inferred
      // from the private controls that happened to be mounted previously.
      await page.route('**/events/**', async route => {
        const url = new URL(route.request().url()); url.searchParams.set('account', 'guest');
        const response = await route.fetch({url: url.href}); await route.fulfill({response});
      });
      await host.locator('[data-event-section="overview"]').click(); await idle();
      check(mode + ': session changes withhold previous private controls', !await host.locator('[data-save-form], [data-interest-form], [data-recommendation-form]').count() && await host.getByRole('link', {name: /^Sign in to save/}).isVisible());
      await page.unroute('**/events/**');
    }

    await page.setViewportSize({width: 1440, height: 900});
    await page.goto(base + '/?selected=true');
    let saved = true;
    await panel.getByText('Reminders', {exact:true}).click();
    await page.route('**/saved/ticketmaster:CSS_0', async route => {saved = !saved; await route.fulfill({json: {event_id: 'ticketmaster:CSS_0', saved}});});
    await panel.locator('[data-save-form] button').click();
    await panel.locator('[data-reminder-id]').waitFor({state: 'hidden'});
    check('Confirmed unsave hides reminder settings', !await panel.locator('[data-reminder-id]').isVisible());
    await panel.locator('[data-save-form] button').click();
    await panel.locator('[data-reminder-id]').waitFor({state: 'visible'});
    check('Confirmed save exposes eligible reminder settings', true);
    await page.unroute('**/saved/ticketmaster:CSS_0');
    await page.route('**/saved/ticketmaster:CSS_0', route => route.fulfill({status: 503, json: {detail: 'Save unavailable. Try again.'}}));
    await panel.locator('[data-save-form] button').click();
    await panel.getByText('Save unavailable. Try again.', {exact: true}).waitFor();
    check('Failed save retains confirmed state and nearby retry', await panel.locator('[data-save-form] button').getAttribute('data-saved') === 'true' && await panel.locator('[data-save-form] button').isEnabled() && await panel.locator('[data-reminder-id]').isVisible());

    for (const status of ['canceled', 'postponed', 'offsale', 'unknown']) {
      await page.goto(base + '/events/ticketmaster:CSS_0?status=' + status + '&stale=true');
      check(status + ': honest status and adjacent stale warning', await page.locator('[data-status="' + status + '"]').isVisible() && await page.getByText('Showing last-known details', {exact: false}).first().isVisible());
      const action = ['canceled', 'postponed'].includes(status) ? 'Check event updates' : 'Verify ticket details';
      check(status + ': supplied ticket link remains named', await page.locator('.ticket-link').and(page.getByRole('link', {name: action + ' on Ticketmaster'})).count() === 1);
    }
    await page.goto(base + '/events/ticketmaster:CSS_0?ticket=missing&account=disabled');
    check('Missing URL has explanation, no fake ticket action', !await page.locator('.ticket-link').count() && await page.getByText("A ticket link hasn't been supplied for this event.").isVisible());
    check('Disabled accounts have no inert action toolbar', !await page.locator('.event-actions button').count());
    await page.goto(base + '/events/ticketmaster:CSS_0?account=guest');
    check('Guest Save keeps sign-in return continuity', (await page.getByRole('link', {name: /^Sign in to save/}).getAttribute('href')).includes('return_to='));
    await page.goto(base + '/events/ticketmaster:CSS_0?account=unavailable');
    check('Unknown saved state is explained', await page.getByText('Saved state could not be loaded. Reload to try again.').isVisible() && !await page.locator('[data-save-form]').count());
    await page.emulateMedia({forcedColors: 'active', reducedMotion: 'reduce'});
    await page.keyboard.press('Tab'); await page.locator('.ticket-link').focus();
    check('Forced colors retain keyboard outline', await page.locator('.ticket-link').evaluate(n => getComputedStyle(n).outlineStyle === 'solid'));

    const touch = await browser.newPage({viewport: {width: 390, height: 844}, hasTouch: true, isMobile: true});
    await touch.goto(base + '/'); await touch.locator('.event-art a').first().tap();
    await touch.locator('#event-context .ticket-link').waitFor();
    check('Touch artwork opens the same complete Overview', await touch.getByRole('heading', {name: 'About the event'}).isVisible());
    const native = await browser.newPage({javaScriptEnabled: false, viewport: {width: 390, height: 844}});
    await native.goto(base + '/'); await native.locator('.event-art a').first().click();
    // A cross-document view transition briefly covers the new page. Without
    // page JavaScript, Playwright's click retry stalls, so let it finish first.
    for (let i = 0; i < 50 && await native.evaluate(() => document.getAnimations().some(a => /view-transition/.test(a.animationName))); i++) await native.waitForTimeout(20);
    check('Native event access exposes details and tickets', await native.locator('.ticket-link').isVisible() && await native.getByText('Bring photo ID.', {exact: false}).isVisible());
    check('Phone shows sections before the entry notice, and the notice before inline tickets', await native.locator('.entry-notice').evaluate(notice => {
      const {top, bottom} = notice.getBoundingClientRect();
      return top >= document.querySelector('.event-section-nav').getBoundingClientRect().bottom &&
        bottom <= document.querySelector('.event-primary-actions .ticket-link').getBoundingClientRect().top;
    }));
    check('The compact ticket action visibly identifies its destination', await native.locator('.ticket-provider').first().evaluate(provider =>
      provider.textContent === 'Ticketmaster' && provider.getBoundingClientRect().width > 44));
    check('Phone overview keeps both ticket controls and app navigation inline', await native.evaluate(() =>
      ['.event-primary-actions > .event-action-group', '.bottom-nav'].every(selector =>
        getComputedStyle(document.querySelector(selector)).position === 'static')));
    await native.locator('.secondary-plan-actions > summary').click();
    await native.locator('[data-reminder-id]').waitFor();
    check('Native Reminders disclosure exposes eligible settings', await native.locator('[data-reminder-id]').isVisible());
    await native.locator('.secondary-plan-actions > summary').press('Enter');
    await native.getByRole('link', {name: 'Questions & tips', exact: true}).press('Enter');
    check('Native section links remain useful', await native.getByRole('heading', {name: 'Questions & tips'}).isVisible());
    await native.getByRole('link', {name: 'Your plans', exact: true}).press('Enter');
    check('Native plans shortcut targets the plans region', new URL(native.url()).hash === '#event-plans');
    await native.getByRole('link', {name: 'Back to event sections'}).press('Enter');
    check('Native return shortcut targets the section links', new URL(native.url()).hash === '#event-sections');
    await page.setViewportSize({width: 320, height: 800});
    for (const status of ['canceled', 'unknown']) {
      await page.goto(base + '/events/ticketmaster:CSS_0?status=' + status + '&stale=true&account=guest');
      check(status + ': long provider action stays in flow and fits a narrow phone', await page.evaluate(() =>
        getComputedStyle(document.querySelector('.event-primary-actions > .event-action-group')).position !== 'sticky' &&
        document.documentElement.scrollWidth <= innerWidth));
    }
    const compact = await browser.newPage({viewport: {width: 320, height: 568}, reducedMotion: 'reduce', hasTouch: true});
    await compact.goto(base + '/events/ticketmaster:CSS_0?artwork=true');
    const photo = compact.locator('.event-identity > .event-image img');
    await photo.waitFor();
    await photo.evaluate(image => image.decode());
    check('Artwork leaves the entire first-screen Tickets target visible on a short phone', await photo.evaluate(image => {
      const ticket = document.querySelector('[data-event-shell] .ticket-link').getBoundingClientRect();
      return ticket.bottom <= innerHeight && ticket.bottom < image.getBoundingClientRect().top;
    }));
    let failCompactSection;
    const compactFailure = new Promise(resolve => {failCompactSection = resolve;});
    await compact.route('**/events/**', async route => {
      await compactFailure;
      await route.fulfill({status: 503, body: 'Unavailable'});
    });
    await compact.locator('[data-event-section="discussion"]').tap();
    const compactStatus = compact.locator('[data-section-status]');
    await compactStatus.filter({hasText: 'Loading Questions'}).waitFor();
    check('Short phone sees pending feedback directly below the section links', await compactStatus.evaluate(node => {
      const top = node.getBoundingClientRect().top;
      const nav = document.getElementById('event-sections').getBoundingClientRect();
      return top >= nav.bottom && top < innerHeight;
    }));
    failCompactSection();
    const compactRetry = compact.locator('[data-section-retry]');
    await compactRetry.waitFor();
    check('Short phone reaches Retry without scrolling', await compactRetry.evaluate(node => node.getBoundingClientRect().bottom <= innerHeight));
    await compact.unroute('**/events/**');
    if (out) {
      const file = path.join(out, 'short-phone-retry.png');
      await compact.screenshot({path: file});
      report.screenshots.push(file);
    }
    for (const [mode, start] of [['preview', '/'], ['page', '/events/ticketmaster:CSS_0']]) {
      await compact.goto(base + start);
      const host = compact.locator('[data-event-shell]');
      if (mode === 'preview') await compact.locator('.event-link').first().tap();
      const tabs = host.locator('.event-section-nav');
      await tabs.waitFor();
      const readingOrder = await host.ariaSnapshot();
      const landmarks = ['heading "A good night in the city"', 'Neighborhood Hall', 'navigation "Event sections"',
        'region "Before you go"', 'link "Tickets on Ticketmaster', 'button "Remove from Saved', 'heading "About the event"', 'region "Your plans"'];
      let previous = -1;
      check(mode + ': accessible reading order goes from event facts to sections, ticket actions, content and plans',
        landmarks.every(landmark => {
          const index = readingOrder.indexOf(landmark);
          const follows = index > previous;
          previous = index;
          return follows;
        }));
      check(mode + ': all sections fit in the initial short phone viewport', await tabs.locator('a').evaluateAll(links =>
        links.length === 3 && new Set(links.map(link => link.offsetTop)).size === 1 && links.every(link => {
           const rect = link.getBoundingClientRect();
           return rect.top >= 0 && rect.bottom <= innerHeight && rect.height >= 44 && rect.width >= 44 &&
            link.scrollWidth <= link.clientWidth + 1;
        })));
      check(mode + ': the initial short phone viewport reaches Tickets after the entry notice', await host.locator('.ticket-link').evaluate(link => {
        const rect = link.getBoundingClientRect();
        return rect.top >= 0 && rect.bottom <= innerHeight;
      }));
      check(mode + ': short phone keeps bottom navigation in flow', await compact.locator('.bottom-nav').evaluate(nav => getComputedStyle(nav).position === 'static'));
      const beforeJump = compact.url();
      await host.getByRole('link', {name: 'Your plans', exact: true}).press('Enter');
      check(mode + ': the plans shortcut moves focus without changing the URL', compact.url() === beforeJump &&
        await host.locator('#event-plans').evaluate(node => node === document.activeElement &&
          node.getBoundingClientRect().top >= 0 && node.getBoundingClientRect().bottom <= innerHeight));
      await host.getByRole('link', {name: 'Back to event sections'}).press('Enter');
      check(mode + ': the return shortcut moves focus without changing the URL', compact.url() === beforeJump &&
        await tabs.evaluate(node => node === document.activeElement));
      await tabs.locator('[data-event-section="discussion"]').tap();
      await host.locator('[data-section="discussion"]:not([aria-busy])').waitFor();
      check(mode + ': reduced-motion tap loads the discussion', await host.getByRole('heading', {name: 'Questions & tips', exact: true}).isVisible());
      await compact.setViewportSize({width: 390, height: 844});
      await compact.evaluate(() => { document.documentElement.style.fontSize = '200%'; });
      await compact.locator('html[data-short-viewport]').waitFor();
      check(mode + ': enlarged text keeps bottom navigation in flow', await compact.locator('.bottom-nav').evaluate(nav => getComputedStyle(nav).position === 'static'));
      const overview = tabs.locator('[data-event-section="overview"]');
      await overview.press('Enter');
      await host.locator('[data-section="overview"]:not([aria-busy])').waitFor();
      await compact.waitForFunction(() => {
        const link = document.querySelector('[data-event-shell] [data-event-section="overview"]');
        const rect = link.getBoundingClientRect();
        return document.activeElement === link && rect.top >= 0 && rect.bottom <= innerHeight;
      });
      check(mode + ': reduced-motion keyboard navigation retains fully visible focus', true);
      const ticket = host.locator('.ticket-link');
      await ticket.focus();
      await compact.waitForFunction(() => {
        const ticket = document.querySelector('[data-event-shell] .ticket-link');
        const rect = ticket.getBoundingClientRect();
        return document.activeElement === ticket && rect.top >= 0 && rect.bottom <= innerHeight;
      });
      check(mode + ': enlarged text keeps the focused ticket control fully visible', true);
      await compact.setViewportSize({width: 844, height: 390});
      await compact.waitForFunction(() => {
        const active = document.activeElement;
        if (!active?.matches('[data-event-shell] .ticket-link')) return false;
        const rect = active.getBoundingClientRect();
        if (rect.top < 0 || rect.bottom > innerHeight || rect.left < 0 || rect.right > innerWidth) return false;
        return [[rect.left + 3, rect.top + rect.height / 2], [rect.right - 3, rect.top + rect.height / 2]]
          .every(([x, y]) => active.contains(document.elementFromPoint(x, y)));
      });
      check(mode + ': landscape with enlarged text keeps focused controls clear of overlays',
        await compact.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      await compact.setViewportSize({width: 320, height: 568});
    }
    await compact.close();
    const shortMotion = await browser.newPage({viewport: {width: 390, height: 600}, reducedMotion: 'no-preference'});
    await shortMotion.goto(base + '/events/ticketmaster:CSS_0');
    await shortMotion.evaluate(() => scrollTo(0, document.documentElement.scrollHeight));
    const footerNav = shortMotion.locator('.bottom-nav');
    await footerNav.getByRole('link', {name: 'Discover'}).waitFor();
    check('Short phone with motion keeps the footer navigation in flow as it scrolls', await footerNav.evaluate(nav => {
      const style = getComputedStyle(nav);
      return style.position === 'static' && style.translate === 'none';
    }));
    await shortMotion.close();

    const live = await browser.newPage({viewport: {width: 320, height: 568}, hasTouch: true, reducedMotion: 'reduce'});
    live.on('pageerror', error => report.errors.push(error.message));
    await live.route('**/api/v1/me/live-activity-preferences', route => route.fulfill({status: 401}));
    await live.addInitScript(() => {
      window.EventSource = class extends EventTarget {
        constructor() { super(); window.recommendationStream = this; }
        close() {}
      };
    });
    const emitCount = (recommendation_count, as_of = '2026-10-07T12:01:00Z') => live.evaluate(({recommendation_count, as_of}) => {
      recommendationStream.dispatchEvent(new MessageEvent('counts.snapshot', {
        data: JSON.stringify({as_of, items: [{event_id: 'ticketmaster:CSS_0', recommendation_count, interested_count: 0}]}),
      }));
    }, {recommendation_count, as_of});
    const liveURL = base + '/events/ticketmaster:CSS_0?section=community&live=true&return_to=%2Fcommunity';
    await live.goto(liveURL + '&activity=none');
    await live.waitForFunction(() => window.recommendationStream);
    const recs = live.locator('[data-event-recommendations]');
    const latest = recs.getByRole('link', {name: 'See latest recommendations'});
    const empty = recs.locator('[data-recommendation-empty]');
    const composer = recs.locator('[data-recommendation-editor] > summary');
    const reason = recs.locator('textarea');
    await emitCount(1, '2026-10-07T11:59:00Z');
    check('A cached mismatch older than the rendered page does not flag it as stale', !await latest.isVisible() && await empty.isVisible());
    await emitCount(0);
    check('Matching live count preserves the empty state without a notice', await empty.isVisible() && !await latest.isVisible());
    await composer.tap();
    await reason.fill('Draft kept while the first recommendation arrives.');
    const draftTop = await reason.evaluate(node => node.getBoundingClientRect().top + scrollY);
    await emitCount(1);
    check('First live recommendation reveals a link instead of a count with no cards',
      await latest.isVisible() && !await empty.isVisible() && !await recs.locator('.list-meta').isVisible() &&
      (await recs.getByRole('status').textContent()).includes('doesn’t show the latest recommendations'));
    check('First live recommendation keeps the open editor in place',
      await reason.inputValue() === 'Draft kept while the first recommendation arrives.' &&
      await reason.evaluate((node, top) => node === document.activeElement &&
        node.getBoundingClientRect().top + scrollY === top, draftTop));
    await composer.tap();
    await latest.focus();
    await emitCount(0);
    check('Matching count after a live change does not remove the focused link',
      await latest.evaluate(node => node === document.activeElement && !node.hidden));
    if (out) {
      const file = path.join(out, 'recommendations-update-phone.png');
      await live.screenshot({path: file});
      report.screenshots.push(file);
    }
    await latest.press('Enter');
    await live.waitForURL('**/recommendations?return_to=%2Fcommunity');
    check('Latest recommendations opens the existing public list with the browsing origin',
      await live.locator('.rec-card').count() === 1);

    await live.goto(liveURL);
    await live.waitForFunction(() => window.recommendationStream);
    check('Returning from the public list restores the saved draft',
      await reason.isVisible() && await reason.inputValue() === 'Draft kept while the first recommendation arrives.');
    await reason.fill('Draft kept while another visitor withdraws.');
    await emitCount(0);
    check('Withdrawal leaves the count and card in the same snapshot, and preserves the active draft',
      await latest.isVisible() && await recs.locator('.list-meta').textContent() === '1 recommendation' &&
      await recs.locator('.rec-card').count() === 1 && await reason.inputValue() === 'Draft kept while another visitor withdraws.' &&
      await reason.evaluate(node => node === document.activeElement));
    await live.evaluate(() => { document.documentElement.style.fontSize = '200%'; });
    await latest.focus();
    check('Update link reflows at 200% and provides a 44px target',
      await latest.evaluate(node => node.offsetHeight >= 44 && document.documentElement.scrollWidth <= innerWidth));
    if (engine === 'chromium') {
      await live.emulateMedia({forcedColors: 'active'});
      await live.keyboard.press('Shift+Tab');
      await live.keyboard.press('Tab');
      check('Latest link has visible keyboard focus in forced colors',
        await latest.evaluate(node => node === document.activeElement && getComputedStyle(node).outlineStyle !== 'none'));
      await live.emulateMedia({forcedColors: 'none'});
    }
    if (process.env.AXE_SCRIPT) {
      await live.addScriptTag({path: process.env.AXE_SCRIPT});
      const violations = await live.evaluate(async () => (await axe.run()).violations.map(v => v.id));
      check('Recommendations update accessibility: ' + violations.join(', '), violations.length === 0);
      report.accessibility.push({name: 'recommendations-update', violations});
    }
    if (out) {
      const enlarged = path.join(out, 'recommendations-update-enlarged.png');
      await live.screenshot({path: enlarged});
      report.screenshots.push(enlarged);
      await live.evaluate(() => { document.documentElement.style.fontSize = ''; });
      await composer.click();
      await live.setViewportSize({width: 1280, height: 900});
      const desktop = path.join(out, 'recommendations-update-desktop.png');
      await live.screenshot({path: desktop, fullPage: true});
      report.screenshots.push(desktop);
    }
    await live.setViewportSize({width: 390, height: 844});
    await live.route('**/recommendations?return_to=%2Fcommunity', async route => {
      const response = await route.fetch({url: route.request().url() + '&activity=none'});
      await route.fulfill({response});
    });
    await latest.tap();
    await live.waitForURL('**/recommendations?return_to=%2Fcommunity');
    check('Touch opens the current empty list after a withdrawal',
      await live.getByText('No one has recommended this event yet.', {exact: false}).isVisible() &&
      !await live.locator('.rec-card').count());
    await live.close();
    const nativeRecommendations = await browser.newPage({javaScriptEnabled: false, viewport: {width: 390, height: 844}});
    await nativeRecommendations.goto(liveURL);
    check('Without JavaScript the recommendation snapshot and native composer remain usable',
      await nativeRecommendations.locator('.rec-card').count() === 1 &&
      await nativeRecommendations.locator('[data-recommendation-editor] > summary').isVisible() &&
      await nativeRecommendations.locator('[data-recommendation-latest]').isHidden());
    await nativeRecommendations.close();

    // Reveals inside the scrolling desktop preview must leave the results beside it in place.
    const beside = await browser.newPage({viewport: {width: 1440, height: 900}});
    beside.on('pageerror', error => report.errors.push(error.message));
    // The fixture has no conversation route: serve the discussion section with a far-down selected post.
    await beside.route('**/events/*/discussions/**', async route => {
      const response = await route.fetch({url: base + '/events/' + new URL(route.request().url()).pathname.split('/')[2] + '?section=discussion'});
      await route.fulfill({response, body: (await response.text()).replace(/data-(section|context)-thread=""/g, 'data-$1-thread="css-question"')
        .replace('<div data-section-body>', '<div data-section-body><div style="block-size: 1600px"></div><article class="discussion-post" id="post-css-late">Late reply</article>')});
    });
    const besideIdle = () => beside.waitForFunction(() => document.querySelector('#event-context .context-heading') &&
      !document.querySelector('#event-context[aria-busy], [data-event-section-region][aria-busy]') && !document.getAnimations().some(a => a.playState === 'running'));
    const stays = async (name, start, act, shown) => {
      await beside.goto(base + start); await besideIdle();
      await beside.evaluate(() => scrollTo(0, 200));
      const documentScroll = await beside.evaluate(() => scrollY);
      await act(); await besideIdle();
      check(name, await beside.evaluate(() => scrollY) === documentScroll && await beside.evaluate(selector => {
        const rect = document.querySelector(selector).getBoundingClientRect(), bounds = document.getElementById('event-context').getBoundingClientRect();
        return rect.top >= bounds.top && rect.bottom <= bounds.bottom;
      }, shown));
    };
    const selectPost = () => beside.evaluate(() => {
      history.pushState(null, '', '/?selected_event=ticketmaster%3ACSS_0&section=discussion&selected_thread=css-question&discussion_post=css-late');
      dispatchEvent(new PopStateEvent('popstate'));
    });
    await stays('Preview opening at a selected post scrolls only the preview', '/?selected_event=ticketmaster%3ACSS_1', selectPost, '#post-css-late');
    await stays('Section switching to a selected post scrolls only the preview', '/?selected_event=ticketmaster%3ACSS_0&section=discussion', selectPost, '#post-css-late');
    await stays('Revealing section navigation scrolls only the preview', '/?selected_event=ticketmaster%3ACSS_0', async () => {
      // A section link below the navigation, reached by scrolling the preview.
      await beside.evaluate(() => {
        const preview = document.getElementById('event-context');
        const link = Object.assign(document.createElement('a'), {href: '/events/ticketmaster:CSS_0?section=discussion', textContent: 'Low section link'});
        link.dataset.panelLink = ''; link.style.display = 'block'; link.style.blockSize = '44px';
        preview.querySelector('[data-section-body]').append(Object.assign(document.createElement('div'), {style: 'block-size: 1200px'}), link);
        preview.scrollTop = preview.scrollHeight;
      });
      const box = await beside.getByText('Low section link').boundingBox();
      await beside.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
      await beside.locator('#event-context [data-section="discussion"]').waitFor();
    }, '#event-context .event-section-nav');
    await beside.close();

    check('No browser runtime errors', !report.errors.length);
    if (out) fs.writeFileSync(path.join(out, 'event-discovery-checks.json'), JSON.stringify(report, null, 2));
    console.log(JSON.stringify({checks: report.checks.length, accessibility: report.accessibility.length, screenshots: report.screenshots.length}));
  } finally {await browser.close();}
})().catch(error => {console.error(error); process.exitCode = 1;});
