// Puppeteer E2E test for navigation by clicks.
// Usage: node puppeteer_click_test.mjs <ws-endpoint> <shop-url>

import puppeteer from 'puppeteer-core';
import assert from 'node:assert/strict';

const [wsEndpoint, shopURL] = process.argv.slice(2);

const browser = await puppeteer.connect({ browserWSEndpoint: wsEndpoint });

// follow runs an action and waits for the page it leads to.
async function follow(page, action) {
  await Promise.all([page.waitForNavigation({ timeout: 5000 }), action()]);
}

try {
  const [page] = await browser.pages();
  await page.goto(shopURL, { timeout: 5000 });

  console.log('Test 1: click a link...');
  await follow(page, () => page.click('#order'));
  assert.equal(page.url(), `${shopURL}/order`);
  assert.equal(await page.evaluate(() => document.title), 'Order');

  console.log('Test 2: a hidden element cannot be clicked...');
  await assert.rejects(page.click('#hidden'), /not clickable/);

  console.log('Test 3: an incomplete form is not submitted...');
  await page.click('#buy');
  assert.equal(page.url(), `${shopURL}/order`);
  assert.equal(await page.$eval('#qty', el => el.validity.valueMissing), true);

  console.log('Test 4: fill in and submit the form...');
  await page.$eval('#qty', el => { el.value = '3'; });
  await page.click('label[for=gift]');
  assert.equal(await page.$eval('#gift', el => el.checked), true);
  await follow(page, () => page.click('#buy'));
  assert.equal(page.url(), `${shopURL}/bought`);
  assert.equal(await page.$eval('p', el => el.textContent), 'qty=3 gift=on');

  console.log('Test 5: navigate by script...');
  await follow(page, () => page.$eval('#home', el => el.click()));
  assert.equal(page.url(), `${shopURL}/`);
  await follow(page, () => page.evaluate(() => { location.href = '/order'; }));
  assert.equal(page.url(), `${shopURL}/order`);

  console.log('Test 6: wait for a promise, return objects by value...');
  const value = await page.evaluate(async n => {
    await new Promise(resolve => setTimeout(resolve, 50));
    return { list: [n, 2], nested: { ok: true } };
  }, 1);
  assert.deepEqual(value, { list: [1, 2], nested: { ok: true } });

  console.log('Test 7: load the same page again...');
  await page.goto(`${shopURL}/order`, { timeout: 5000 });
  await page.goto(`${shopURL}/order`, { timeout: 5000 });
  const link = await page.$('#home');
  await follow(page, () => link.click());
  assert.equal(page.url(), `${shopURL}/`);

  console.log('PASS: all click tests passed');
} finally {
  await browser.disconnect();
}
