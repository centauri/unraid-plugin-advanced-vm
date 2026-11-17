import { defineConfig } from "@playwright/test";
export default defineConfig({
  testDir: "tests/browser",
  use: { baseURL: "http://127.0.0.1:8765", headless: true },
  webServer: {
    command: "python3 -m http.server 8765 --bind 127.0.0.1 --directory .",
    url: "http://127.0.0.1:8765/tests/fixtures/preview.html",
    reuseExistingServer: false,
  },
  reporter: "list",
});
