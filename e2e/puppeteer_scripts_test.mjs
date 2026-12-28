// Interception of the scripts of a page, on a server that runs them.
// Usage: node puppeteer_scripts_test.mjs <ws-endpoint> <html-server-url>

import puppeteer from 'puppeteer-core';
import assert from 'node:assert/strict';

const [wsEndpoint, url] = process.argv.slice(2);
const browser = await puppeteer.connect({ browserWSEndpoint: wsEndpoint });

try {
  const page = await browser.newPage();
  const requests = [];
  const responses = [];
  page.on('request', (request) => {
    const path = new URL(request.url()).pathname;
    requests.push(`${request.resourceType()} ${path}`);
    if (path === '/blocked.js') request.abort();
    else request.continue();
  });
  page.on('response', (response) => responses.push(new URL(response.url()).pathname));
  await page.setRequestInterception(true);

  await page.goto(`${url}/`, { waitUntil: 'load', timeout: 5000 });
  assert.strictEqual(await page.evaluate(() => document.title), 'start a.js');
  assert.deepStrictEqual(requests.sort(), ['document /', 'script /a.js', 'script /blocked.js']);
  assert.deepStrictEqual(responses.sort(), ['/', '/a.js']);
  console.log('PASS');
} finally {
  await browser.disconnect();
}
