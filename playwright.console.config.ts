import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: "./tests/console",
  workers: 1,
  timeout: 20000,
  retries: 0,
  outputDir: "./output/console-browser",
  reporter: "list",
  use: {
    channel: "chrome",
    headless: true,
    serviceWorkers: "block",
    trace: "off",
    screenshot: "off",
    video: "off",
  },
});
