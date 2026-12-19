// One disposable development fixture only. No listener, persistent profile,
// stored credentials, network interception, screenshots or retry of a write.
import { chromium } from "playwright";
import { readFileSync } from "node:fs";
import assert from "node:assert/strict";

let phase = "input";
let browser;
try {
  const { origin, email, password, totp } = JSON.parse(readFileSync(0, "utf8"));
  assert.match(origin, /^http:\/\/127\.0\.0\.1:[1-9]\d{3,4}$/);
  assert.equal(new URL(origin).origin, origin);
  assert.match(email, /^smoke-[a-f0-9]{12}@example\.test$/);
  assert.match(totp, /^\d{6}$/);
  phase = "launch";
  browser = await chromium.launch({
    channel: "chrome",
    headless: true,
    args: ["--no-proxy-server"],
  });
  const page = await browser.newPage({ serviceWorkers: "block" });
  page.setDefaultTimeout(8000);
  const button = (name) => page.getByRole("button", { name, exact: true });
  const dialog = page.getByRole("dialog");
  const confirm = async (name) => {
    await dialog.getByLabel("操作原因").fill("独立本地验收");
    await dialog.getByRole("button", { name, exact: true }).click();
    await dialog.waitFor({ state: "hidden" });
  };
  phase = "login";
  await page.goto(origin);
  assert.equal(new URL(page.url()).origin, origin);
  await page.getByLabel(/^邮箱/).fill(email);
  await page.getByLabel(/^密码/).fill(password);
  await page.getByLabel(/^动态口令/).fill(totp);
  const [login] = await Promise.all([
    page.waitForResponse((r) => r.url() === origin + "/bff/login"),
    button("登录").click(),
  ]);
  assert.equal(login.status(), 200);
  phase = "navigation";
  await page.getByRole("link", { name: "应用", exact: true }).first().click();
  await page.getByRole("heading", { name: "应用", exact: true }).waitFor();
  phase = "create";
  await button("创建应用").first().click();
  await dialog.getByLabel("应用名称").fill("本地复核验收");
  await dialog.getByLabel(/^Slug/).fill("local-review");
  await dialog.getByRole("button", { name: "创建", exact: true }).click();
  await page
    .getByRole("heading", { name: "本地复核验收", exact: true })
    .waitFor();
  phase = "policy";
  await page.getByRole("link", { name: "用户", exact: true }).click();
  await button("复核与报表").click();
  await button("开启双人复核").click();
  await confirm("保存策略");
  await button("关闭双人复核").click();
  await confirm("保存策略");
  await button("开启双人复核").waitFor();
  phase = "request";
  await button("创建报表").click();
  await confirm("创建报表");
  phase = "worker";
  for (let i = 0; i < 15 && !(await button("下载汇总 CSV").isVisible()); i++) {
    await page.waitForTimeout(500);
    await button("刷新进度").click();
  }
  phase = "csv";
  const [file] = await Promise.all([
    page.waitForEvent("download"),
    button("下载汇总 CSV").click(),
  ]);
  assert.equal(
    readFileSync(await file.path(), "utf8"),
    "\uFEFF注册日期,总计,已禁用,标记风险,多因素认证,申诉中",
  );
  await file.delete();
  phase = "logout";
  const [out] = await Promise.all([
    page.waitForResponse((r) => r.url() === origin + "/bff/logout"),
    button("退出登录").click(),
  ]);
  assert.equal(out.status(), 204);
  await page.getByRole("heading", { name: "登录控制台" }).waitFor();
  assert.equal(
    (await page.request.get(origin + "/bff/me", { maxRedirects: 0 })).status(),
    401,
  );
  console.log(
    "PASS login+mfa app policy-on/off export csv logout204 anonymous401",
  );
} catch {
  console.error("FAIL " + phase);
  process.exitCode = 1;
} finally {
  await browser?.close();
}
