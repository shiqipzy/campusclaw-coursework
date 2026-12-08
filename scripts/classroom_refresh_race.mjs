// Run after npm --prefix frontend run build; uses an isolated browser and fake API.
import { chromium } from 'playwright-core';
import { readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import assert from 'node:assert/strict';

const root = new URL('../frontend/', import.meta.url);
const server = createServer(async (req, res) => {
  const file = req.url === '/' ? 'classroom.html' : req.url.replace('/classroom-assets/', 'dist/');
  try {
    res.setHeader('Content-Type', file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : 'text/html');
    res.end(await readFile(new URL(file, root)));
  } catch { res.writeHead(404).end(); }
});
await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
const browser = await chromium.launch({executablePath: process.env.BROWSER_BINARY || 'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe', headless:true});
try {
  for (const fail of [false, true]) {
    const page = await browser.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await page.addInitScript(() => sessionStorage.setItem('campusclaw_token', 'test-only'));
    let reads = 0, release;
    let started;
    const waiting = new Promise(resolve => { started = resolve; });
    const held = new Promise(resolve => { release = resolve; });
    await page.route('**/api/**', async route => {
      const path = new URL(route.request().url()).pathname;
      let body = [];
      if (path === '/api/me') body = {role:'teacher',username:'test',class_name:'Test'};
      if (path === '/api/learning-stats') body = [{topic:'保留学情结果',count:7}];
      if (path === '/api/assignments' && route.request().method() === 'POST') body = {id:1};
      if (path === '/api/assignments' && route.request().method() === 'GET' && ++reads > 1) {
        started(); await held;
        if (fail) return route.fulfill({status:503,json:{error:'旧标签请求失败'}});
        body = [{id:1,title:'旧作业结果',topic:'旧标签'}];
      }
      await route.fulfill({json:body});
    });
    await page.goto(`http://127.0.0.1:${server.address().port}/`);
    await page.getByText('发布作业',{exact:true}).click();
    for (const [label,value] of [['标题','测试'],['知识点','方程'],['题目','求解'],['评分标准','正确']]) await page.getByLabel(label,{exact:true}).fill(value);
    await page.getByLabel('截止时间').fill('2027-01-01T12:00');
    await page.getByRole('button',{name:'发布',exact:true}).click();
    await waiting;
    await page.getByRole('button',{name:'学情',exact:true}).click();
    await page.getByText('7 道当前错题',{exact:true}).waitFor();
    const response = page.waitForResponse(r => r.url().endsWith('/api/assignments') && r.request().method() === 'GET');
    release(); await response;
    await page.getByRole('button',{name:'发布',exact:true}).waitFor({state:'detached'});
    await page.waitForTimeout(150);
    assert.equal(await page.getByText('7 道当前错题',{exact:true}).count(),1);
    assert.equal(await page.getByText('旧标签请求失败',{exact:true}).count(),0);
    assert.deepEqual(errors,[]);
    await page.close();
  }
  console.log('PASS: stale refresh success and error cannot overwrite another tab');
} finally { await browser.close(); server.close(); }
