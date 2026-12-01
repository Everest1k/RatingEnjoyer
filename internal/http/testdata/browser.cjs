const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

(async () => {
  const browser = await chromium.launch({
    executablePath: process.env.CHROME_PATH,
    headless: true,
  });
  try {
    const page = await browser.newPage({ viewport: { width: 1360, height: 960 } });
    const avatarResponse = route => route.fulfill({contentType:'image/svg+xml',body:'<svg xmlns="http://www.w3.org/2000/svg" width="76" height="76"><rect width="76" height="76" fill="#231a35"/><text x="22" y="50" fill="#bea9fb" font-size="42">E</text></svg>'});
    await page.route('https://avatar.example/**', avatarResponse);
    async function screenshot(view, name, fullPage = false) {
      const directory = process.env.SCREENSHOTS_DIR;
      if (directory) await view.screenshot({path: path.join(directory, name + '.png'), fullPage});
    }
    async function checkLevel(view, level, color) {
      const badge = view.getByRole('img', {name: `Уровень FACEIT ${level}`, exact: true});
      assert.ok(await badge.isVisible());
      assert.equal(await badge.textContent(), String(level));
      assert.equal(await badge.evaluate(node => getComputedStyle(node).color), color);
      const elo = await view.locator('.profile-elo strong').boundingBox();
      const bounds = await badge.boundingBox();
      assert.ok(bounds.y >= elo.y + elo.height && bounds.x + bounds.width <= view.viewportSize().width);
    }
    await page.goto(process.argv[2]);
    await page.getByRole('heading',{name:'Ссылка на профиль FACEIT',exact:true}).waitFor();
    await screenshot(page, 'home');
    const input = page.getByLabel('Ссылка на профиль FACEIT');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    assert.equal(await input.evaluate(node => node === document.activeElement), true);
    assert.equal(await input.evaluate(node => getComputedStyle(node).outlineStyle), 'solid');
    await input.fill('https://www.faceit.com/en/players/everest8');
    await page.getByRole('button',{name:'Найти игрока'}).click();
    await page.waitForURL('**/players/p1',{timeout:15000});
    const avatar=page.getByRole('img',{name:'Аватар everest8'});
    assert.equal(await avatar.evaluate(img => img.naturalWidth),76);
    assert.equal((await avatar.boundingBox()).width, 96);
    assert.equal((await page.locator('main.shell').boundingBox()).width, 1240);
    assert.ok(await page.locator('.table-shell').evaluate(node => node.scrollWidth <= node.clientWidth));
    await checkLevel(page, 8, 'rgb(255, 167, 104)');
    await screenshot(page, 'profile');
    await page.getByRole('link',{name:'Форма по картам'}).click();
    await page.getByRole('heading',{name:'Форма по картам'}).waitFor();
    await screenshot(page, 'form');
    await page.getByRole('article').filter({hasText:'Dust II'}).getByRole('link',{name:'Посмотреть матч'}).click();
    await page.getByRole('heading',{name:'Team Pulse'}).waitFor();
    assert.match(await page.locator('tr.selected').textContent(), /everest8/);
    assert.match(await page.locator('tr.selected').textContent(), /1,28/);
    await page.getByRole('link',{name:'К истории'}).click();
    await page.locator('a[href*="/matches/m53?map=1"]').click();
    const review = page.getByRole('region',{name:'Руинер матча'});
    assert.match(await review.textContent(), /Явного отставания нет/);
    await page.getByRole('navigation',{name:'Карты серии'}).getByRole('link',{name:'Nuke'}).click();
    await page.getByRole('heading',{name:'Nuke',exact:true}).waitFor();
    assert.match(await review.textContent(), /LowADR[\s\S]*44,0 против 71,0[\s\S]*−27,0 ADR/);
    const reviewRating = review.locator('.review-players p > strong').first();
    const scoreboardRating = page.getByRole('row', {name: /LowADR/}).locator('.rating');
    assert.equal(await reviewRating.textContent(), await scoreboardRating.textContent());
    assert.equal(await reviewRating.evaluate(node => getComputedStyle(node).color),
      await scoreboardRating.evaluate(node => getComputedStyle(node).color));
    assert.equal(await page.getByRole('columnheader',{name:'≈ KAST, %'}).count(), 2);
    assert.equal(await page.getByRole('columnheader',{name:'K/D',exact:true}).count(), 2);
    const score = page.getByRole('region',{name:'Счёт карты'});
    assert.equal(await score.locator('.tone-loss').textContent(), '7');
    assert.equal(await score.locator('.tone-win').textContent(), '13');
    await screenshot(page, 'score', true);
    const mobile = await browser.newPage({viewport: {width:390,height:844}});
    await mobile.route('https://avatar.example/**', avatarResponse);
    await mobile.goto(process.argv[2]);
    assert.ok(await mobile.getByLabel('Ссылка на профиль FACEIT').isVisible());
    assert.ok(await mobile.getByRole('button',{name:'Найти игрока'}).isVisible());
    assert.ok(await mobile.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await screenshot(mobile, 'home-mobile');
    await mobile.goto(new URL('/players/p1', page.url()).href);
    assert.ok(await mobile.getByRole('heading',{name:'История матчей'}).isVisible());
    assert.equal((await mobile.getByRole('img',{name:'Аватар everest8'}).boundingBox()).width, 80);
    assert.ok(await mobile.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    assert.ok(await mobile.locator('.table-shell').evaluate(node => node.scrollWidth <= node.clientWidth));
    await checkLevel(mobile, 8, 'rgb(255, 167, 104)');
    await screenshot(mobile, 'profile-mobile');
    await mobile.goto(page.url());
    await mobile.getByRole('heading',{name:'Nuke',exact:true}).waitFor();
    assert.equal(await mobile.getByRole('columnheader',{name:'≈ KAST, %'}).count(), 2);
    assert.ok(await mobile.getByRole('region',{name:'Руинер матча'}).isVisible());
    assert.ok(await mobile.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    const tables = await mobile.locator('.table-shell').evaluateAll(nodes =>
      nodes.length === 2 && nodes.every(n => getComputedStyle(n).overflowX === 'auto' && n.scrollWidth <= n.clientWidth));
    assert.ok(tables);
    await screenshot(mobile, 'score-mobile', true);
    const badgeColors = [
      'rgb(170, 169, 187)', 'rgb(127, 221, 164)', 'rgb(127, 221, 164)',
      'rgb(245, 206, 114)', 'rgb(245, 206, 114)', 'rgb(245, 206, 114)', 'rgb(245, 206, 114)',
      'rgb(255, 167, 104)', 'rgb(255, 167, 104)', 'rgb(255, 98, 107)',
    ];
    for (const [index, color] of badgeColors.entries()) {
      const level = index + 1;
      await page.goto(new URL(`/players/badge-${level}`, process.argv[2]).href);
      await checkLevel(page, level, color);
    }
    await page.goto(new URL('/players/badge-0', process.argv[2]).href);
    const unknownLevel = page.getByRole('img', {name: 'Уровень FACEIT неизвестен', exact: true});
    assert.ok(await unknownLevel.isVisible());
    assert.equal(await unknownLevel.textContent(), '—');
    await screenshot(page, 'profile-no-level');
    console.log('Chrome: profile, badges 1–10 and missing level, form, series map switch, map review, KAST, 1360px/390px passed');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode=1; });
