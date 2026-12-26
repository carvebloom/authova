import { chromium } from "playwright";
import { createInterface } from "node:readline";
import assert from "node:assert/strict";

const origin = process.argv[2];
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/);
const browser = await chromium.launch({ channel: "chromium", headless: true });
let stage = "startup";
try {
  const page = await browser.newPage();
  page.setDefaultTimeout(12000);
  await page.goto(origin);
  const me = () => page.evaluate(async () => (await fetch("/bff/me")).status);
  for await (const line of createInterface({ input: process.stdin })) {
    const { action, payload } = JSON.parse(line);
    stage = action;
    if (action === "login") {
      for (const [field, key] of [
        ["email", "email"],
        ["current-password", "password"],
        ["one-time-code", "totp"],
      ]) {
        stage = field;
        await page
          .locator('input[autocomplete="' + field + '"]')
          .fill(payload[key]);
      }
      stage = "submit";
      const response = page.waitForResponse(
        (r) => r.url() === origin + "/bff/login",
      );
      await page.locator('form button[type="submit"]').click();
      assert.equal((await response).status(), 200);
      assert.equal(await me(), 200);
    } else if (action === "expired") {
      assert.equal(await me(), 401);
      await page.reload();
      await page.locator('input[autocomplete="email"]').waitFor();
    } else {
      assert.equal(action, "logout");
      const status = await page.evaluate(async () => {
        const { csrf_token } = await (await fetch("/bff/me")).json();
        return (
          await fetch("/bff/logout", {
            method: "POST",
            headers: { "X-CSRF-Token": csrf_token },
          })
        ).status;
      });
      assert.equal(status, 204);
      assert.equal(await me(), 401);
    }
    console.log("OK");
  }
} catch {
  console.error("Browser check failed at", stage);
  process.exitCode = 1;
} finally {
  await browser.close();
}
