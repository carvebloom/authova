import { expect, test, type Page } from "@playwright/test";
import { readFile } from "node:fs/promises";
import { resolve } from "node:path";

// Exercise the compiled SPA without a listener, credentials or upstream services.
const origin = "https://console.example.test";
const dist = resolve(process.env.AUTHOVA_CONSOLE_DIST || "console/web/dist");
const app = {
  id: "one",
  issuer: "https://auth.example.test/a/one",
  app_key: "one",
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
      if (authenticated && pathname === "/bff/apps/one/operations") {
        const query = new URL(req.url()).searchParams;
        if (query.get("view") === "summary") {
          const count = Number(query.get("days"));
          return route.fulfill({
            json: {
              total: 1264,
              disabled: 12,
              mfa: 879,
              active: 1252,
              flagged: 4,
              appeals: 2,
              sessions: 341,
              dau: 152,
              wau: 623,
              mau: 950,
              channels: { email: 921, phone: 343 },
              alerts: 3,
              recent: [
                { created_at: 1797381000, action: "user.disable" },
                { created_at: 1797379380, action: "user.register" },
                { created_at: 1797377400, action: "session.create" },
              ],
              days: Array.from({ length: count }, (_, i) => ({
                date: new Date(Date.UTC(2026, 11, 17 - count + i))
                  .toISOString()
                  .slice(0, 10),
                new: [14, 21, 16, 32, 27, 48, 35][i % 7],
                active: [110, 115, 170, 130, 128, 167, 152][i % 7],
                logins: 185 + i,
                failed: 5 + (i % 5),
                verified: 145 + i,
              })),
            },
          });
        }
        if (query.get("view") === "access")
          return route.fulfill({
            json: {
              direct: true,
              review: false,
              actions: ["disable"],
              review_actions: [],
              bulk_review_actions: [],
            },
          });
        if (query.get("view") === "users")
          return route.fulfill({
            json: {
              items: [
                {
                  id: "staff-1",
                  name: "示例成员",
                  status: "active",
                  epoch: 2,
                  revision: 1,
                  created: "2026-12-02T08:00:00Z",
                  password: true,
                  mfa: false,
                  flag: false,
                  appeal: false,
                  reset: false,
                  until: 0,
                },
              ],
              next: "",
            },
          });
      }
      if (authenticated && pathname === "/bff/apps/one")
        return route.fulfill({ json: app });
      if (authenticated && pathname === "/bff/apps/one/clients")
        return route.fulfill({
          json: {
            items: [
              {
                id: "client-one",
                app_id: app.id,
                name: "团队工作台",
                client_id: "avc_example_team_workspace",
                status: "active",
                config_version: 1,
                kind: "confidential",
                grant_types: ["authorization_code"],
                allowed_scopes: ["openid", "profile"],
                redirect_uris: [
                  "https://team.example.test/auth/callback",
                  "https://workspace.example.test/auth/callback",
                ],
              },
            ],
            next_cursor: null,
          },
        });
      if (authenticated && pathname === "/bff/organizations/team")
        return route.fulfill({
          json: {
            app,
            organization: {
              id: "team",
              name: "研发团队",
              slug: "team",
              identity_app_id: app.id,
              status: "active",
              config_version: 1,
            },
          },
        });
      if (authenticated && pathname === "/bff/organizations/team/members") {
        const client = new URL(req.url()).searchParams.get("client_id");
        const grant = {
          id: "grant",
          member_id: "member-one",
          organization_id: "team",
          app_id: "one",
          client_id: "avc_example_team_workspace",
          status: "active",
          config_version: 1,
        };
        return route.fulfill({
          json: {
            ...(client === grant.client_id
              ? { admission_client_id: client, admissions: [grant] }
              : {}),
            items: [
              {
                id: "member-one",
                user_id: "demo-workspace-001",
                organization_id: "team",
                app_id: "one",
                display_name: "研发成员",
                role: "member",
                status: "active",
                config_version: 1,
              },
            ],
            next_cursor: null,
          },
        });
      }
      if (authenticated && pathname === "/bff/apps/one/users")
        return route.fulfill({
          json: {
            items:
              new URL(req.url()).searchParams.get("q") === "demo@example.test"
                ? [
                    {
                      id: "example-member-01",
                      app_id: app.id,
                      display_name: "演示成员",
                      status: "active",
                    },
                  ]
                : [],
            next_cursor: null,
          },
        });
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
      await page.route("**/bff/organizations?*", (route) => {
        const query = new URL(route.request().url()).searchParams;
        const found = query.get("search") === "west";
        return route.fulfill({
          json: {
            items: found
              ? [
                  {
                    id: "west-id",
                    slug: "west",
                    name: "西区团队",
                    status: "active",
                    identity_app_id: "realm",
                  },
                ]
              : [],
            next_cursor: null,
          },
        });
      });
      const search = page.getByRole("searchbox", { name: "搜索组织" });
      await search.fill("west");
      await expect(page.getByText("西区团队", { exact: true })).toBeVisible();
      await page.getByRole("button", { name: "创建组织" }).click();
      await page.getByRole("searchbox", { name: "查找共享组织" }).fill("west");
      const realm = page.getByRole("combobox", { name: "身份域" });
      await realm.selectOption("west-id");
      await expect(realm).toHaveValue("west-id");
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      ).toBe(true);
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

for (const width of [375, 1280]) {
  test(
    "OIDC callback selection and member lookup at " + width + "px",
    async ({ page }) => {
      await page.setViewportSize({ width, height: 820 });
      const unexpected = await mount(page, true);
      await page.goto(origin + "/#/apps/one/clients");
      const guide = page.getByRole("button", { name: "接入指南" });
      await guide.click();
      const dialog = page.getByRole("dialog");
      const fits = () =>
        dialog.evaluate((el) => el.scrollWidth <= el.clientWidth);
      const copy = dialog.getByText("复制登录配置");
      await expect(copy).toHaveCount(0);
      const callback = "https://workspace.example.test/auth/callback";
      await dialog.getByRole("combobox").selectOption(callback);
      await expect(dialog.locator("pre")).toContainText(callback);
      await expect(copy).toBeVisible();
      expect(await fits()).toBe(true);
      const pictures = process.env.AUTHOVA_CONSOLE_SCREENSHOTS;
      if (pictures)
        await page.screenshot({
          animations: "disabled",
          path: resolve(pictures, `guide-${width}.png`),
        });
      await page.keyboard.press("Escape");
      await expect(guide).toBeFocused();
      await page.goto(origin + "/#/organizations/team");
      await page.getByText("项目总览").click();
      await page
        .getByLabel("按项目核对登录权限")
        .selectOption("avc_example_team_workspace");
      await expect(page.getByText("本页已开放 1 · 未核实 0")).toBeVisible();
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      ).toBe(true);
      if (pictures)
        await page.screenshot({
          animations: "disabled",
          fullPage: true,
          path: resolve(pictures, `overview-${width}.png`),
        });
      await page.getByText("返回成员").click();
      await page.getByRole("button", { name: "添加成员" }).click();
      const search = dialog.getByRole("searchbox");
      await search.fill("demo@example.test");
      await search.press("Enter");
      await dialog.getByLabel(/选择身份域/).selectOption("example-member-01");
      expect(await fits()).toBe(true);
      if (pictures)
        await page.screenshot({
          animations: "disabled",
          path: resolve(pictures, `member-${width}.png`),
        });
      await dialog.getByText("核对变更").click();
      await expect(dialog).toContainText("example-member-01");
      await dialog.getByText("取消").click();
      expect(unexpected).toEqual([]);
    },
  );
}

for (const width of [375, 1280])
  test(
    "dashboard trend and bounded ban at " + width + "px",
    async ({ page }) => {
      await page.setViewportSize({ width, height: 850 });
      const unexpected = await mount(page, true);
      await page.goto(origin + "/#/dashboard");
      await expect(page.getByText("1,264")).toBeVisible();
      const fits = () =>
        page.evaluate(() => document.documentElement.scrollWidth <= innerWidth);
      expect(await fits()).toBe(true);
      const pictures = process.env.AUTHOVA_CONSOLE_SCREENSHOTS;
      if (pictures)
        await page.screenshot({
          animations: "disabled",
          fullPage: true,
          path: resolve(pictures, `dashboard-${width}.png`),
        });
      await page.getByLabel("统计周期").selectOption("90");
      await expect(page.locator(".ops-chart button")).toHaveCount(90);
      await page
        .getByRole("button", { name: "密码验证失败", exact: true })
        .click();
      await expect(page.locator(".ops-chart button").first()).toHaveAttribute(
        "aria-label",
        /密码验证失败/,
      );
      expect(await fits()).toBe(true);
      const bars = page.locator(".ops-chart button");
      await expect(page.locator('.ops-chart button[tabindex="0"]')).toHaveCount(
        1,
      );
      await bars.last().press("Home");
      await expect(bars.first()).toBeFocused();
      await expect(bars.first()).toBeInViewport();
      await page.keyboard.press("ArrowRight");
      await expect(bars.nth(1)).toBeFocused();
      await page.keyboard.press("End");
      await expect(bars.last()).toBeFocused();
      await expect(bars.last()).toBeInViewport();
      await page.getByRole("button", { name: /首日/ }).click();
      await expect(bars.first()).toBeInViewport();
      await page.getByRole("button", { name: /末日/ }).click();
      await expect(bars.last()).toBeInViewport();
      const file = page.waitForEvent("download");
      await page.getByText("导出每日 CSV").click();
      const csv = await file;
      expect(csv.suggestedFilename()).toMatch(/^authova-.*\.csv$/);
      const lines = (await readFile(await csv.path(), "utf8")).split("\r\n");
      expect(lines).toHaveLength(91);
      expect(lines[0]).toBe(
        "\uFEFF日期 UTC+8,新增用户,登录用户,成功会话,密码验证失败",
      );
      expect(lines[90]).toBe("2026-12-16,48,167,274,9");
      await csv.delete();
      await page.goto(origin + "/#/apps/one/users");
      await expect(page.getByLabel("搜索用户")).toBeVisible();
      await page.getByRole("button", { name: "用户目录" }).click();
      const summary = page.waitForEvent("download");
      await page.getByText("导出筛选汇总 CSV").click();
      const directory = await summary;
      expect(await readFile(await directory.path(), "utf8")).toBe(
        "\uFEFF注册日期 (UTC+8),账号数,已禁用,已绑定 MFA,已标记风险,待复核申诉\r\n2026-12-02,1,0,0,0,0",
      );
      await directory.delete();
      await page.getByLabel("选择 staff-1").check();
      await expect(
        page.getByRole("button", { name: "强制全部下线", exact: true }),
      ).toHaveCount(0);
      await page.getByRole("button", { name: "封禁", exact: true }).click();
      const dialog = page.getByRole("dialog");
      await dialog.getByLabel("封禁期限").selectOption("168");
      await expect(dialog).toContainText("staff-1");
      await dialog.getByLabel("操作原因").fill("测试操作 · 复核异常登录");
      expect(await fits()).toBe(true);
      if (pictures)
        await page.screenshot({
          animations: "disabled",
          path: resolve(pictures, `ban-${width}.png`),
        });
      await dialog.getByText("取消").click();
      expect(unexpected).toEqual([]);
    },
  );

test("dashboard search, ranking and access loss on mobile", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 850 });
  const unexpected = await mount(page, true);
  let apps = Array.from({ length: 40 }, (_, i) => ({
    ...app,
    id: "app-" + i,
    name: "应用 " + i,
    slug: "billing-" + i,
  }));
  const counts: number[] = [];
  await page.route("**/bff/apps**", (route) => {
    const u = new URL(route.request().url());
    if (u.pathname === "/bff/apps")
      return route.fulfill({ json: { items: apps, next_cursor: null } });
    const report = {
      total: 10,
      active: 10,
      disabled: 0,
      mfa: 1,
      flagged: 0,
      appeals: 0,
      sessions: 0,
      dau: 0,
      wau: 0,
      mau: 0,
      alerts: 0,
      channels: {},
      recent: [],
      days: Array.from({ length: 7 }, (_, i) => ({
        date: "2026-12-0" + (i + 1),
        new: 1,
        active: 0,
        logins: 0,
        verified: 0,
        failed: 0,
      })),
    };
    if (u.pathname === "/bff/apps/dashboard/summary") {
      const ids = u.searchParams.get("ids")!.split(",");
      counts.push(ids.length);
      return route.fulfill({
        json: Object.fromEntries(ids.map((id) => [id, report])),
      });
    }
    if (u.pathname === "/bff/apps/app-31/operations")
      return route.fulfill({ json: report });
    return route.fallback();
  });
  await page.goto(origin + "/#/dashboard");
  await expect(page.getByText("400", { exact: true })).toBeVisible();
  expect(counts).toEqual([20, 20]);
  await page.getByRole("button", { name: "下一页" }).click();
  await expect(
    page.getByRole("link", { name: "应用 10", exact: true }),
  ).toBeVisible();
  await page.getByLabel("搜索统计应用").fill("billing-31");
  await page.getByLabel("统计应用", { exact: true }).selectOption("app-31");
  await expect(
    page.getByRole("link", { name: "应用 31", exact: true }),
  ).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
  apps = apps.filter((a) => a.id !== "app-31");
  await page
    .locator(".ops-controls")
    .first()
    .getByRole("button", { name: "刷新" })
    .click();
  await expect(page.getByText(/所选应用已不可见/)).toBeVisible();
  await expect(page.locator(".ops-chart")).toHaveCount(0);
  expect(unexpected).toEqual([]);
});

test("mobile job reconciliation discards stale versions without repeating a write", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 850 });
  const unexpected = await mount(page, true);
  const writes: unknown[] = [];
  await page.route(origin + "/bff/apps/one/operations?*", (route) => {
    const req = route.request();
    const query = new URL(req.url()).searchParams;
    if (query.get("view") === "rule")
      return route.fulfill({
        json: { profile: "default", principal: "", revision: 1, expires: 0 },
      });
    if (query.get("view") !== "work") return route.fallback();
    if (req.method() === "POST") {
      writes.push(req.postDataJSON());
      return route.fulfill({ status: 409, json: { code: "conflict" } });
    }
    const second = query.get("cursor") === "first";
    const updated = second && writes.length > 0;
    return route.fulfill({
      json: {
        owner: true,
        can_export: true,
        viewer: "platform",
        next_cursor: second ? "" : "first",
        items: [
          {
            id: second ? "second" : "first",
            maker: "platform",
            kind: "export",
            state: updated ? "paused" : "queued",
            rows: second ? 42 : 20,
            from: 1704067200,
            to: 1704153600,
            expires: 1999999999,
            revision: updated ? 2 : 1,
          },
        ],
      },
    });
  });
  await page.goto(origin + "/#/apps/one/users");
  await page.getByRole("button", { name: "复核与报表" }).click();
  await page.getByRole("button", { name: "下一页" }).click();
  await expect(page.getByText("返回第一页创建报表")).toBeVisible();
  await page.getByRole("button", { name: "暂停", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("已统计 42 人");
  await dialog.getByLabel("操作原因").fill("暂停演示");
  await dialog.getByRole("button", { name: "暂停", exact: true }).click();
  await dialog
    .getByRole("button", { name: "重新加载最新状态", exact: true })
    .click();
  await expect(dialog).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "继续", exact: true }),
  ).toBeVisible();
  await expect(page.getByText("第 2 页")).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
  await page.getByText("返回第一页创建报表").click();
  await expect(
    page.getByRole("button", { name: "创建报表", exact: true }),
  ).toBeVisible();
  expect(writes).toEqual([
    { action: "pause", id: "second", revision: 1, reason: "暂停演示" },
  ]);
  expect(unexpected).toEqual([]);
});

for (const width of [320, 375, 768, 1280]) {
  test(
    "account selection and failed reconciliation at " + width + "px",
    async ({ page }) => {
      await page.setViewportSize({ width, height: width === 320 ? 568 : 800 });
      await page.emulateMedia({
        colorScheme: width === 768 ? "dark" : "light",
        reducedMotion: "reduce",
      });
      const unexpected = await mount(page, true);
      let posts = 0;
      let failedRead = false;
      const items = Array.from({ length: 50 }, (_, i) => ({
        id: "01928374-5678-7000-a000-" + String(i).padStart(12, "0"),
        name: "示例成员 " + (i + 1),
        status: "active",
        epoch: 1,
        revision: 2,
        created: "2026-12-02T08:00:00Z",
        mfa: i % 2 === 0,
      }));
      await page.route("**/operations*", (route) => {
        const req = route.request();
        if (req.method() === "POST") {
          posts++;
          return route.fulfill({ status: 503, json: { code: "unavailable" } });
        }
        if (new URL(req.url()).searchParams.get("view") !== "users")
          return route.fallback();
        if (posts && !failedRead) {
          failedRead = true;
          return route.fulfill({ status: 503, json: { code: "unavailable" } });
        }
        return route.fulfill({ json: { items, next: "" } });
      });
      await page.goto(origin + "/#/apps/one/users");
      const button = (name: string) =>
        page.getByRole("button", { name, exact: true });
      const tab = button("用户目录");
      await tab.hover();
      await expect
        .poll(() =>
          tab.evaluate((el) => {
            const luminance = (rgb: string) => {
              const channels = rgb
                .match(/[0-9]+/g)!
                .slice(0, 3)
                .map((value) => {
                  const n = Number(value) / 255;
                  return n <= 0.04045
                    ? n / 12.92
                    : ((n + 0.055) / 1.055) ** 2.4;
                });
              return (
                channels[0]! * 0.2126 +
                channels[1]! * 0.7152 +
                channels[2]! * 0.0722
              );
            };
            const css = getComputedStyle(el),
              a = luminance(css.color),
              b = luminance(css.backgroundColor);
            return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
          }),
        )
        .toBeGreaterThanOrEqual(4.5);
      const nav = page.getByRole("navigation", { name: "应用内导航" });
      await expect(nav.getByText("审计日志")).toBeInViewport();
      expect(await nav.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(
        true,
      );
      const first = page.getByLabel("选择 " + items[0]!.id);
      const last = page.getByLabel("选择 " + items[49]!.id);
      await first.check();
      const pictures = process.env.AUTHOVA_CONSOLE_SCREENSHOTS;
      if (pictures)
        await page.screenshot({
          path: resolve(pictures, "users-" + width + ".png"),
          animations: "disabled",
        });
      await button("封禁").click();
      const period = page.getByLabel("封禁期限");
      await period.selectOption("permanent");
      await expect(button("永久封禁 1 个账号")).toBeVisible();
      await button("取消").click();
      await first.uncheck();
      await last.check();
      await expect(button("封禁")).toBeInViewport();
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      ).toBe(true);
      if (pictures)
        await page.screenshot({
          path: resolve(pictures, "selection-" + width + ".png"),
          animations: "disabled",
        });
      await button("封禁").click();
      await expect(period).toHaveValue("24");
      await expect(page.getByRole("dialog")).toContainText(items[49]!.id);
      await page.getByLabel("操作原因").fill("仅模拟核对失败");
      await button("确认封禁 1 个账号").click();
      await expect(period).toBeDisabled();
      const retry = button("重新加载最新状态");
      await retry.click();
      await expect(page.getByRole("dialog")).toContainText("未能读取最新状态");
      await expect(period).toBeDisabled();
      await page.keyboard.press("Escape");
      await expect(page.getByRole("dialog")).toBeVisible();
      await retry.click();
      await expect(page.getByRole("dialog")).toHaveCount(0);
      await expect(last).not.toBeChecked();
      expect(posts).toBe(1);
      expect(unexpected).toEqual([]);
    },
  );
}
