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
    await page.route('https://avatar.example/**', route => route.fulfill({contentType:'image/svg+xml',body:'<svg xmlns="http://www.w3.org/2000/svg" width="76" height="76"><rect width="76" height="76" fill="#244032"/><text x="22" y="50" fill="#a8f383" font-size="42">E</text></svg>'}));
    async function screenshot(view, name, fullPage = false) {
      const directory = process.env.SCREENSHOTS_DIR;
      if (directory) await view.screenshot({path: path.join(directory, name + '.png'), fullPage});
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
    await page.getByRole('link',{name:'Форма по картам'}).click();
    await page.getByRole('heading',{name:'Форма по картам'}).waitFor();
    await screenshot(page, 'form');
    await page.getByRole('article').filter({hasText:'Dust II'}).getByRole('link',{name:'Посмотреть матч'}).click();
    await page.getByRole('heading',{name:'Team Pulse'}).waitFor();
    assert.match(await page.locator('tr.selected').textContent(), /everest8/);
    assert.match(await page.locator('tr.selected').textContent(), /1,28/);
    await page.getByRole('link',{name:'К истории'}).click();
    await page.locator('a[href*="/matches/m53?map=1"]').click();
    const review = page.getByRole('region',{name:'Кто просел на карте'});
    assert.match(await review.textContent(), /Явного отставания нет/);
    await page.getByRole('navigation',{name:'Карты серии'}).getByRole('link',{name:'Nuke'}).click();
    await page.getByRole('heading',{name:'Nuke',exact:true}).waitFor();
    assert.match(await review.textContent(), /LowADR[\s\S]*44,0 против 71,0[\s\S]*−27,0 ADR/);
    assert.equal(await page.getByRole('columnheader',{name:'≈ KAST, %'}).count(), 2);
    await screenshot(page, 'score', true);
    const mobile = await browser.newPage({viewport: {width:390,height:844}});
    await mobile.goto(process.argv[2]);
    assert.ok(await mobile.getByLabel('Ссылка на профиль FACEIT').isVisible());
    assert.ok(await mobile.getByRole('button',{name:'Найти игрока'}).isVisible());
    assert.ok(await mobile.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await screenshot(mobile, 'home-mobile');
    await mobile.goto(page.url());
    await mobile.getByRole('heading',{name:'Nuke',exact:true}).waitFor();
    assert.equal(await mobile.getByRole('columnheader',{name:'≈ KAST, %'}).count(), 2);
    assert.ok(await mobile.getByRole('region',{name:'Кто просел на карте'}).isVisible());
    assert.ok(await mobile.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    const tables = await mobile.locator('.table-shell').evaluateAll(nodes =>
      nodes.length === 2 && nodes.every(n => getComputedStyle(n).overflowX === 'auto' && n.scrollWidth <= n.clientWidth));
    assert.ok(tables);
    await screenshot(mobile, 'score-mobile', true);
    console.log('Chrome: profile, form, series map switch, map review, KAST on both teams, 1360px/390px passed');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode=1; });
