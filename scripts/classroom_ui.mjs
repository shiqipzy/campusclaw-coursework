import { chromium } from 'playwright-core';
import { readFileSync } from 'node:fs';
import assert from 'node:assert/strict';

const config = Object.fromEntries(readFileSync(new URL('../.env', import.meta.url), 'utf8')
  .replace(/^\uFEFF/,'').split(/\r?\n/).filter(line => line.includes('=')).map(line => line.split(/=(.*)/s).slice(0,2)));
const base = process.env.TEST_BASE_URL || 'http://127.0.0.1:18083';
if (new URL(base).port === '18084') throw new Error('Use a separate port for browser tests that create data.');
const browser = await chromium.launch({
  executablePath: process.env.BROWSER_BINARY || 'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe',
  headless: true,
});
const title = '浏览器回归测试 ' + Date.now();
const errors = [];
const teacher = await browser.newPage();
const student = await browser.newPage({viewport:{width:390,height:844}});
async function login(page, user) {
  page.on('pageerror', error => errors.push(error.message));
  await page.goto(base + '/classroom.html');
  await page.getByLabel('用户名').fill(user);
  await page.getByLabel('密码').fill(config[user.toUpperCase() + '_PASSWORD']);
  await page.getByRole('button',{name:'登录',exact:true}).click();
  await page.getByRole('heading',{name:'班级作业'}).waitFor();
}
try {
  await login(teacher,'teacher_a');
  await teacher.getByText('发布作业',{exact:true}).click();
  await teacher.getByLabel('标题').fill(title);
  await teacher.getByLabel('知识点').fill('一元一次方程');
  await teacher.getByLabel('题目').fill('解 x + 3 = 7。');
  await teacher.getByLabel('评分标准').fill('x=4 得满分。');
  const due = new Date(Date.now() + 3600000);
  const localDue = new Date(due.getTime() - due.getTimezoneOffset()*60000).toISOString().slice(0,16);
  await teacher.getByLabel('截止时间').fill(localDue);
  await teacher.getByRole('button',{name:'发布',exact:true}).click();
  await teacher.getByRole('heading',{name:title}).waitFor();
  await login(student,'student_a1');
  const card = student.getByRole('article').filter({has:student.getByRole('heading',{name:title})});
  await card.getByLabel('我的作答').fill('x=2');
  const accepted = student.waitForResponse(r => r.request().method()==='POST' && r.url().endsWith('/submissions'));
  await card.getByRole('button',{name:'提交作业'}).click();
  assert.equal((await accepted).status(),202);
  await card.getByText('批改完成',{exact:true}).waitFor();
  await student.getByRole('button',{name:'错题复习'}).click();
  const review = student.getByRole('article').filter({has:student.getByRole('heading',{name:title})});
  await review.getByLabel('复习日期').fill('2026-12-08');
  await review.getByRole('button',{name:'确认加入清单'}).click();
  await review.getByLabel('再次作答').fill('两边减3，x=4。');
  await review.getByRole('button',{name:'记录再次作答'}).click();
  await review.getByText('历史作答').waitFor();
  assert.equal(await student.evaluate(() => document.documentElement.scrollWidth > innerWidth),false);
  assert.deepEqual(errors,[]);
  console.log('PASS: Edge desktop teacher and 390px mobile student workflows');
} finally {
  await browser.close();
}
