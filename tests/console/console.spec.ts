import { expect, test, type Page } from "@playwright/test";
import { resolve } from "node:path";

// Exercise the compiled SPA without a listener, credentials or upstream services.
const origin = "https://console.example.test";
const dist = resolve(process.env.AUTHOVA_CONSOLE_DIST || "console/web/dist");
const app = {
  id: "one",
  name: "测试应用",
  slug: "team-" + "a".repeat(50),
  status: "active",
  created_at: "2026-01-01T12:00:00Z",
};

async function mount(page: Page, authenticated: boolean) {
  const unexpected: string[] = [];
  page.on("pageerror", (error) => unexpected.push(error.name));
  await page.route("**/*", (route) => {
    const req = route.request();
    const { origin: host, pathname } = new URL(req.url());
    if (host === origin && req.method() === "GET") {
      if (pathname === "/favicon.svg")
        return route.fulfill({ path: resolve(dist, "favicon.svg") });
      if (pathname === "/")
        return route.fulfill({ path: resolve(dist, "index.html") });
      if (/^\/assets\/[\w.-]+\.(js|css|svg)$/.test(pathname))
        return route.fulfill({ path: resolve(dist, pathname.slice(1)) });
      if (pathname === "/bff/me")
        return authenticated
          ? route.fulfill({
              json: {
                operator: {
                  id: "platform",
                  role: "owner",
                  email: "owner@example.test",
                },
                csrf_token: "fixture",
              },
            })
          : route.fulfill({ status: 401, json: { code: "unauthorized" } });
      if (
        authenticated &&
        ["/bff/apps", "/bff/organizations"].includes(pathname)
      )
        return route.fulfill({
          json: {
            items: pathname === "/bff/apps" ? [app] : [],
            next_cursor: null,
          },
        });
    }
    unexpected.push(pathname);
    return route.abort();
  });
  return unexpected;
}

test("login link prefills only a public key and switching tabs never submits", async ({
  page,
}) => {
  const unexpected = await mount(page, false);
  await page.goto(origin + "/#/login?app_key=team_example");
  await expect(page.getByLabel("App Key")).toHaveValue("team_example");
  await page.getByRole("tab", { name: "应用管理" }).press("Home");
  await expect(page.getByRole("tab", { name: "平台管理" })).toBeFocused();
  await expect(page.getByLabel("密码", { exact: true })).toHaveAttribute(
    "type",
    "password",
  );
  expect(unexpected).toEqual([]);
});

for (const width of [375, 1280]) {
  test(
    "application list and organization setup at " + width + "px",
    async ({ page }) => {
      await page.setViewportSize({ width, height: 780 });
      const unexpected = await mount(page, true);
      await page.goto(origin + "/#/apps");
      await expect(page.getByText(app.name, { exact: true })).toBeVisible();
      expect(
        await page
          .locator(".table-scroll")
          .evaluate((el) => el.scrollWidth <= el.clientWidth),
      ).toBe(true);
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      ).toBe(true);
      if (width < 800)
        await page.getByRole("button", { name: "打开导航" }).click();
      await page.getByRole("link", { name: "团队组织" }).click();
      await page.getByRole("button", { name: "创建组织" }).click();
      const slug = page.getByLabel("组织标识");
      await slug.fill("invalid slug");
      expect(
        await slug.evaluate((el: HTMLInputElement) => el.checkValidity()),
      ).toBe(false);
      await slug.fill("team-one");
      expect(
        await slug.evaluate((el: HTMLInputElement) => el.checkValidity()),
      ).toBe(true);
      await page.keyboard.press("Escape");
      await expect(page.getByRole("dialog")).toHaveCount(0);
      await expect(
        page.getByRole("button", { name: "创建组织" }),
      ).toBeFocused();
      expect(unexpected).toEqual([]);
    },
  );
}
