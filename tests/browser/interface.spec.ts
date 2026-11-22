import fs from "node:fs";
import { test, expect, type Page } from "@playwright/test";
const uuid = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee";
const definition = {
  vcpus: 4,
  maxVcpus: 8,
  memoryKiB: 8388608,
  maxMemoryKiB: 8388608,
  machine: "pc-q35",
  nvram: "/mnt/cache/test/nvram",
  tpm: false,
  balloon: true,
  hostDevices: 0,
  disks: [
    {
      target: "vda",
      source: "/mnt/cache/test/disk.qcow2",
      format: "qcow2",
      bus: "virtio",
      readOnly: false,
      backing: false,
    },
  ],
  nics: [
    { mac: "52:54:00:12:34:56", bridge: "br0", model: "virtio", link: "up" },
  ],
};
async function mockHostPathPicker(page: Page) {
  await page.addInitScript(() => {
    const jq = (node: HTMLElement) => ({
      stop() {},
      fileTreeAttach(options: {pickfilter: string}, file: (p:string) => void, folder: (p:string) => void) {
        const menu = node.nextElementSibling as HTMLElement;
        node.addEventListener("click", () => {
          menu.style.display = menu.style.display === "none" ? "block" : "none";
          if (menu.childElementCount) return;
          const entries = options.pickfilter === "DIRECTORIES_ONLY" ? ["/mnt/fast/", "/mnt/fast/VM files/"]
            : options.pickfilter === "iso" ? ["/mnt/fast/installation.iso"] : ["/mnt/ssd/domains/selected.qcow2"];
          for (const path of entries) {
            const item = document.createElement("button");
            item.type = "button";
            item.textContent = path.endsWith("/") ? path : path.split("/").pop()!;
            item.onclick = e => { e.preventDefault(); if (path.endsWith("/")) folder(path); else file(path); };
            menu.append(item);
          }
        });
      }
    });
    Object.assign(jq, {fn: {fileTreeAttach:true}});
    (window as any).jQuery = jq;
  });
}

async function openInventory(page: Page) {
  await page.reload();
  await page.getByRole("navigation", {name:"Advanced VM navigation"})
    .getByRole("button", {name:"Virtual machines", exact:true}).click();
}
async function openComponentSettings(page: Page, ...titles: string[]) {
  for (const title of titles) {
    const summary = page.getByText(title, {exact:true}).and(page.locator(".avm-setting-fold > summary"));
    await summary.click();
  }
}
function deviceMenu(page: Page, area: "Storage" | "Network") {
  return page.getByRole("navigation", {
    name: area === "Storage" ? "Storage devices" : "Network adapters",
  });
}
function deviceChoice(page: Page, area: "Storage" | "Network", name: string) {
  return deviceMenu(page, area).getByRole("button", {
    name: new RegExp("^" + name + "(?: |$)"),
  });
}
function recoveryChoice(
  page: Page,
  menu: "Snapshot timeline" | "Backup sets",
  name: string | RegExp,
) {
  return page
    .getByRole("navigation", { name: menu, exact: true })
    .getByRole("button", { name, exact: typeof name === "string" });
}
test.beforeEach(async ({ page }) => {
  let settings = {
    revision: "settings-1",
    version: 1,
    enabled: true,
    allowChanges: false,
    stateDirectory: "",
    monitoring: true,
    sampleSeconds: 60,
    logging: true,
    history: false,
    notifications: false,
    organization: { [uuid]: { group: "Infrastructure", tags: ["linux"] } },
  };
  await page.route("**/api.php*", async (route) => {
    const req = route.request();
    if (req.method() === "POST") {
      const params = new URLSearchParams(req.postData() || "");
      expect(params.get("csrf_token")).toBe("fixture-token");
      expect(req.headers()["x-advanced-vm-csrf"]).toBe("fixture-token");
      const body = JSON.parse(params.get("payload") || "{}");
      if (body.action === "settings.apply") {
        expect(body.revision).toBe(settings.revision);
        settings = { ...body.settings, revision: "settings-2" };
        return route.fulfill({ json: { changed: true } });
      }
      return route.fulfill({
        status: 409,
        json: { error: "Mutation disabled in browser fixture" },
      });
    }
    const query = new URL(req.url()).searchParams;
    const name = query.get("resource");
    if (name === "disk-growth")
      return route.fulfill({
        json: {
          vmId: query.get("vmId"),
          target: query.get("target"),
          revision: "one",
          available: true,
          capacity: "8589934592",
        },
      });
    const values: any = {
      backups: {
        configured: true,
        directory: "/mnt/backup",
        vmId: query.get("vmId") || undefined,
        sets: [],
      },
      snapshots: {
        vmId: query.get("vmId"),
        complete: true,
        writable: true,
        entries: [],
        warnings: [],
      },
      settings,
      status: { compatible: true },
      hosts: [
        {
          label: "Local host",
          status: "online",
          inventory: {
            name: "Fixture",
            os: "7.3.4",
            plugin: "test",
            at: new Date().toISOString(),
            vms: [],
          },
        },
      ],
      tasks: [],
      "task-history": {jobs:[]},
      "vm-ids": [uuid, "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee"],
      "protection-evidence": {},
      "backup-targets": [],
      vms: [
        {
          uuid,
          name: "Home services",
          state: "running",
          revision: "one",
          active: definition,
          saved: definition,
          capabilities: { "disk.grow": { available: true, modes: ["live"] } },
        },
        {
          uuid: "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee",
          name: "<img src=x onerror=alert(1)>",
          state: "shut off",
          revision: "two",
          saved: definition,
          capabilities: {},
        },
      ],
    };
    await route.fulfill({
      json: values[name || ""] || { enabled: true, samples: [] },
    });
  });
  await page.goto("/tests/fixtures/preview.html");
});
test("a VM deep link selects the native panel on the first load and reload", async ({page}) => {
  await page.setViewportSize({width:390, height:844});
  const shell = `<main id="displaybox">
    <nav class="tabs" role="tablist">
      <button role="tab" aria-selected="true">Virtual Machines</button>
      <button role="tab" aria-selected="false">VM Usage Statistics</button>
      <button role="tab" aria-selected="false">Advanced VM</button>
    </nav>
    <section role="tabpanel" id="tab1-panel">Native inventory</section>
    <section role="tabpanel" id="tab1-panel" hidden>Native usage</section>
    <section role="tabpanel" id="tab2-panel" hidden><div id="avm-root"></div></section>
    <script>
      const tabs = [...document.querySelectorAll('[role=tab]')];
      const panels = document.querySelectorAll('[role=tabpanel]');
      tabs.forEach((tab,i) => tab.onclick = () => tabs.forEach((item,j) => {
        item.setAttribute('aria-selected', String(i === j));
        panels[j].hidden = i !== j;
      }));
      window.AVM = {csrf:'fixture-token',catalog:{}};
    </script><script defer src="/web/assets/app.js"></script></main>`;
  await page.route("**/VMs", route => route.fulfill({contentType:"text/html", body:shell}));
  const native = page.getByRole("tab", {name:"Virtual Machines"});
  const advanced = page.getByRole("tab", {name:"Advanced VM"});
  for (const path of ["/VMs", "/VMs#avm/unknown"]) {
    await page.goto(path);
    await expect(native).toHaveAttribute("aria-selected","true");
  }
  const link = "/VMs#avm/vm/" + uuid + "/backups/schedule%3Ashared%3A0123456789abcdef0123456789abcdef";
  await page.goto("about:blank");
  await page.goto(link);
  await expect(advanced).toHaveAttribute("aria-selected","true");
  await expect(page.getByRole("heading",{name:"Selected schedule unavailable"})).toBeVisible();
  await native.click();
  await expect(native).toHaveAttribute("aria-selected","true");
  await page.reload();
  await expect(advanced).toHaveAttribute("aria-selected","true");
  await expect(page.getByRole("heading",{name:"Selected schedule unavailable"})).toBeVisible();
  await expect(page).toHaveURL(url => url.pathname + url.hash === link);
});
test("inventory, filtering and hostile names stay inert", async ({ page }) => {
  await expect(
    page.getByRole("button", { name: "Home services", exact: true }),
  ).toBeVisible();
  await expect(page.locator("#avm-root img")).toHaveCount(0);
  await page.getByRole("searchbox").fill("linux");
  await expect(
    page.getByRole("button", { name: "Home services", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", {
      name: "<img src=x onerror=alert(1)>",
      exact: true,
    }),
  ).toHaveCount(0);
});
test("settings are separated and mutations default off", async ({ page }) => {
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page.getByRole("button", { name: "Disks", exact: true }).click();
  await expect(
    page.getByText("VM changes are disabled in Settings", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await expect(
    page.getByRole("checkbox", { name: "Enable experimental VM changes" }),
  ).not.toBeChecked();
  await page
    .getByRole("checkbox", { name: "Enable experimental VM changes" })
    .check();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Monitoring" })
    .click();
  await page
    .getByRole("checkbox", { name: "Collect local statistics" })
    .uncheck();
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  await page.reload();
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await expect(page.getByRole("checkbox", {name:"Collect local statistics"})).not.toBeChecked();
  await page.getByRole("navigation",{name:"Settings sections"}).getByRole("button",{name:"General",exact:true}).click();
  await expect(page.getByLabel("Enable experimental VM changes")).toBeChecked();
});
test("state and backup destinations persist independently", async ({
  page,
}) => {
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Storage" })
    .click();
  await page
    .getByLabel("State directory", { exact: true })
    .fill("/mnt/fast/avm/state");
  await page
    .getByLabel("Default backup directory", { exact: true })
    .fill("/mnt/bulk/avm/backups");
  await expect(
    page.getByText(
      "Stopped VM backups use this destination. Recovery files use the separate restore directory.",
      {
        exact: true,
      },
    ),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  await page.reload();
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Storage" })
    .click();
  await expect(page.getByLabel("State directory", { exact: true })).toHaveValue(
    "/mnt/fast/avm/state",
  );
  await expect(
    page.getByLabel("Default backup directory", { exact: true }),
  ).toHaveValue("/mnt/bulk/avm/backups");
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Persistent history" })
    .click();
  await expect(
    page.getByRole("checkbox", {
      name: "Store metric history on a pool",
    }),
  ).not.toBeChecked();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Storage" })
    .click();
  await page.getByLabel("Default backup directory", { exact: true }).fill("");
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Storage" })
    .click();
  await expect(page.getByLabel("State directory", { exact: true })).toHaveValue(
    "/mnt/fast/avm/state",
  );
  await expect(
    page.getByLabel("Default backup directory", { exact: true }),
  ).toHaveValue("");
});
test("desktop and mobile layout", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  await expect(
    page.getByRole("button", { name: "Home services", exact: true }),
  ).toBeVisible();
  await page.screenshot({ path: "dist/interface-desktop.png", fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(
    page.getByRole("heading", { name: "Advanced VM", exact: true }),
  ).toBeVisible();
  await page.screenshot({ path: "dist/interface-mobile.png", fullPage: true });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
});

test("a reviewed change uses one stable submission key over local HTTP", async ({
  page,
}) => {
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page
    .getByRole("checkbox", { name: "Enable experimental VM changes" })
    .check();
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  let submitted = false;
  await page.route("**/api.php", async (route) => {
    const params = new URLSearchParams(route.request().postData() || "");
    const body = JSON.parse(params.get("payload") || "{}");
    if (body.action === "plan")
      return route.fulfill({
        json: {
          id: "stable-preview-fixture",
          change: body.change,
          expires: new Date(Date.now() + 120000).toISOString(),
          beforeScopes: { live: { value: "8589934592" } },
          before: { capacity: "8589934592" },
        },
      });
    if (body.action === "submit") {
      expect(body.key).toBe("stable-preview-fixture");
      expect(body.planId).toBe(body.key);
      submitted = true;
      return route.fulfill({ json: { id: "task-fixture" } });
    }
    return route.fallback();
  });
  await page.getByRole("button", { name: "Virtual machines", exact: true }).click();
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page.getByRole("button", { name: "Disks", exact: true }).click();
  await page
    .getByLabel("New total capacity", { exact: true })
    .selectOption("17179869184");
  await page
    .getByRole("button", { name: "Review change", exact: true })
    .click();
  await expect(
    page.getByText(
      "Guest partitions and filesystems must be expanded separately.",
    ),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "Apply reviewed change", exact: true })
    .click();
  await expect(page.getByRole("button", {name:"View task", exact:true})).toBeVisible();
  expect(submitted).toBe(true);
});

test("a stopped VM reviews capacity and submits an offline grow for its eligible disk", async ({
  page,
}) => {
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page
    .getByRole("checkbox", { name: "Enable experimental VM changes" })
    .check();
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  await page.route("**/api.php?resource=vms", (route) =>
    route.fulfill({
      json: [
        {
          uuid,
          name: "Offline fixture",
          state: "shut off",
          revision: "offline",
          saved: {
            ...definition,
            disks: [
              { ...definition.disks[0], offlineGrow: true },
              { ...definition.disks[0], target: "vdb", readOnly: true },
            ],
          },
          capabilities: {
            "disk.grow": { available: true, modes: ["offline"] },
          },
        },
      ],
    }),
  );
  await page.route("**/api.php?*resource=disk-growth*", (route) => {
    const target = new URL(route.request().url()).searchParams.get("target");
    return route.fulfill({
      json: {
        vmId: uuid,
        revision: "offline",
        target,
        available: target === "vda",
        capacity: "8589934592",
        reason: target === "vda" ? "" : "Read-only disk",
      },
    });
  });
  let submitted = false;
  await page.route("**/api.php", async (route) => {
    const params = new URLSearchParams(route.request().postData() || "");
    const body = JSON.parse(params.get("payload") || "{}");
    if (body.action === "plan") {
      expect(body.change).toMatchObject({
        kind: "disk.grow",
        mode: "offline",
        target: "vda",
        value: "17179869184",
      });
      return route.fulfill({
        json: {
          id: "stable-preview-fixture",
          change: body.change,
          expires: new Date(Date.now() + 120000).toISOString(),
          beforeScopes: { offline: { value: "8589934592" } },
          before: { capacity: "8589934592" },
        },
      });
    }
    if (body.action === "submit") {
      expect(body.key).toBe("stable-preview-fixture");
      expect(body.planId).toBe(body.key);
      submitted = true;
      return route.fulfill({ json: { id: "task-fixture" } });
    }
    return route.fallback();
  });
  await openInventory(page);
  await page
    .getByRole("button", { name: "Offline fixture", exact: true })
    .click();
  await page.getByRole("button", { name: "Disks", exact: true }).click();
  await expect(page.getByLabel("Apply mode", { exact: true })).toHaveValue(
    "offline",
  );
  await expect(
    deviceMenu(page, "Storage").getByRole("button", { name: /^vd[ab] / }),
  ).toHaveCount(2);
  await page
    .getByLabel("New total capacity", { exact: true })
    .selectOption("17179869184");
  await page
    .getByRole("button", { name: "Review change", exact: true })
    .click();
  await expect(page.getByText("Current disk capacity in bytes")).toBeVisible();
  await expect(
    page.getByText(
      "Guest partitions and filesystems must be expanded separately.",
    ),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "Apply reviewed change", exact: true })
    .click();
  await expect(page.getByRole("button", {name:"View task", exact:true})).toBeVisible();
  expect(submitted).toBe(true);
});

test("Dutch presentation, English fallback and keyboard access", async ({
  page,
}) => {
  const read = (path: string) =>
    Object.fromEntries(
      fs
        .readFileSync(path, "utf8")
        .trim()
        .split("\n")
        .map((line) => {
          const i = line.indexOf("=");
          return [line.slice(0, i), line.slice(i + 1)];
        }),
    );
  const en = read("web/locales/en_US.txt"),
    nl = read("web/locales/nl_NL.txt");
  const catalog = Object.fromEntries(
    Object.entries(en).map(([key, source]) => [source, nl[key] || source]),
  );
  catalog["Home services"] = "Must never replace a VM name";
  delete catalog["Local host"];
  await page.route("**/preview.html", (route) =>
    route.fulfill({
      contentType: "text/html",
      body: fs
        .readFileSync("tests/fixtures/preview.html", "utf8")
        .replace("catalog:{}", "catalog:" + JSON.stringify(catalog)),
    }),
  );
  await page.reload();
  await expect(
    page.getByRole("button", { name: "Virtuele machines", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Home services", exact: true }),
  ).toBeVisible();
  const settings = page.getByRole("button", {
    name: "Instellingen",
    exact: true,
  });
  await settings.focus();
  await page.keyboard.press("Enter");
  await page
    .getByRole("navigation")
    .getByRole("button", { name: "Monitoring", exact: true })
    .click();
  await expect(
    page.getByRole("checkbox", { name: "Lokale statistieken verzamelen" }),
  ).toBeVisible();
  await page
    .getByRole("navigation")
    .getByRole("button", { name: "Opslag", exact: true })
    .click();
  await expect(
    page.getByLabel("Standaardmap voor back-ups", { exact: true }),
  ).toBeVisible();
  await page
    .getByRole("navigation")
    .getByRole("button", { name: "Blijvende historie", exact: true })
    .click();
  await expect(
    page.getByRole("checkbox", { name: "Meetgeschiedenis op een pool opslaan" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Hosts", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Local host", exact: true }),
  ).toBeVisible();
});
test("dark surface and settings remain usable on a narrow screen", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.addStyleTag({
    content: "body { background: #1c1c1c; color: #ececec; }",
  });
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page.getByRole("combobox", { name: "Settings sections" }).selectOption("Monitoring");
  await expect(
    page.getByRole("checkbox", { name: "Collect local statistics" }),
  ).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
  await page.screenshot({
    path: "dist/interface-dark-settings.png",
    fullPage: true,
  });
});

test("resource history follows UUID after a rename and ignores reused names", async ({
  page,
}) => {
  await page.route("**/api.php?*resource=metric-range", (route) =>
    route.fulfill({
      json: {
        samples: [
          {
            at: "2026-11-14T10:00:00Z",
            data: {
              [uuid]: {
                "cpu.time": 0,
                "vcpu.current": 4,
                "balloon.current": 1048576,
              },
              "Home services": { "cpu.time": 0, "balloon.current": 999999999 },
            },
          },
          {
            at: "2026-11-14T10:01:00Z",
            data: {
              [uuid]: {
                "cpu.time": 60000000000,
                "vcpu.current": 4,
                "balloon.current": 1048576,
              },
              "Home services": { "cpu.time": 0, "balloon.current": 999999999 },
            },
          },
        ],
      },
    }),
  );
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await expect(page.getByText("25.0%", { exact: true })).toBeVisible();
  await expect(
    page.locator(".avm-trend-key dd").filter({ hasText: /^1\.0 GiB$/ }),
  ).toBeVisible();
});

test("saved history is explicit, paginated and does not start collection", async ({
  page,
}) => {
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Storage" })
    .click();
  await page
    .getByLabel("State directory", { exact: true })
    .fill("/mnt/test/advanced-vm");
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Monitoring" })
    .click();
  await page
    .getByRole("checkbox", { name: "Collect local statistics" })
    .uncheck();
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  let reads = 0;
  await page.route("**/api.php?*", async (route) => {
    const url = new URL(route.request().url());
    if (url.searchParams.get("resource") !== "history") return route.fallback();
    expect(url.searchParams.get("vmId")).toBe(uuid);
    reads++;
    expect(url.searchParams.get("before")).toBe(
      reads === 1 ? "" : "2026-11-14T10:00:00Z",
    );
    return route.fulfill({
      json: {
        samples: [],
        nextBefore: reads === 1 ? "2026-11-14T10:00:00Z" : undefined,
      },
    });
  });
  await page.getByRole("button", { name: "Virtual machines", exact: true }).click();
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Browse saved samples", exact: true })
    .click();
  await expect(
    page.getByText(
      "Showing saved pool history. Reading history does not enable monitoring.",
    ),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "Older samples", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "Older samples", exact: true }),
  ).toHaveCount(0);
  expect(reads).toBe(2);
  await page
    .getByRole("button", { name: "Back to chart period", exact: true })
    .click();
  await expect(
    page.getByText("Monitoring is disabled.", { exact: true }),
  ).toBeVisible();
});

test("CPU counter resets and vCPU transitions produce gaps, not false utilization", async ({
  page,
}) => {
  let scenario = 0;
  await page.route("**/api.php?*resource=metric-range", (route) =>
    route.fulfill({
      json: {
        samples: [
          {
            at: "2026-11-14T10:00:00Z",
            data: {
              [uuid]: {
                "cpu.time": 1000000000,
                "vcpu.current": 4,
                "balloon.current": 1048576,
              },
            },
          },
          {
            at: "2026-11-14T10:01:00Z",
            data: {
              [uuid]: {
                "cpu.time":
                  scenario === 0
                    ? 100
                    : scenario === 1
                      ? 2000000000
                      : undefined,
                "vcpu.current": scenario === 1 ? 8 : 4,
                "balloon.current": 1048576,
              },
            },
          },
        ],
      },
    }),
  );
  for (scenario = 0; scenario < 3; scenario++) {
    await openInventory(page);
    await page
      .getByRole("button", { name: "Home services", exact: true })
      .click();
    await expect(
      page
        .locator(".avm-trend")
        .filter({
          has: page.getByRole("heading", { name: "CPU utilization history" }),
        })
        .getByText("unavailable", { exact: true }),
    ).toBeVisible();
    await expect(page.getByText("0.0%", { exact: true })).toHaveCount(0);
    await expect(
      page.locator('svg[aria-label="CPU utilization history"] path'),
    ).toHaveAttribute("d", "");
  }
});

const hardwareFixture = {
  at: "2026-11-14T10:00:00Z",
  cpus: [
    { id: 0, online: true, socket: 0, core: 0, siblings: "0,2" },
    { id: 1, online: false, socket: 0, core: 1, siblings: "1,3" },
  ],
  pci: [
    {
      address: "0000:03:00.0",
      vendor: "0x1234",
      device: "0x5678",
      class: "0x030000",
      driver: "vfio-pci",
      group: 0,
    },
    {
      address: "0000:03:00.1",
      vendor: "0x1234",
      device: "0x5679",
      class: "0x040300",
      driver: "snd_hda_intel",
      group: 0,
    },
  ],
  warnings: [],
};
const hardwareVMs = [
  {
    uuid,
    name: "Home services",
    state: "running",
    revision: "hardware-one",
    active: {
      ...definition,
      cpuMode: "host-passthrough",
      topology: { sockets: 1, cores: 2, threads: 2 },
      vcpuPins: [{ id: 0, cpuSet: "0,2" }],
      pciDevices: [
        { address: "0000:03:00.0", managed: true, source: "hostdev" },
      ],
    },
    saved: {
      ...definition,
      cpuMode: "custom",
      cpuModel: "FixtureCPU",
      topology: { sockets: 1, cores: 4, threads: 2 },
      vcpuPins: [{ id: 0, cpuSet: "1,3" }],
      pciDevices: [
        { address: "0000:03:00.0", managed: true, source: "hostdev" },
      ],
    },
    capabilities: {},
  },
  {
    uuid: "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee",
    name: "<img src=x onerror=alert(1)>",
    state: "shut off",
    revision: "hardware-two",
    saved: {
      ...definition,
      pciDevices: [
        { address: "0000:03:00.1", managed: true, source: "hostdev" },
      ],
    },
    capabilities: {},
  },
];
test("hardware loads when its section opens and compares active/saved CPU and IOMMU assignments", async ({
  page,
}) => {
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Monitoring" })
    .click();
  await page
    .getByRole("checkbox", { name: "Collect local statistics" })
    .uncheck();
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  let reads = 0;
  await page.route("**/api.php?resource=vms", (r) =>
    r.fulfill({ json: hardwareVMs }),
  );
  await page.route("**/api.php?resource=hardware", (r) => {
    reads++;
    return r.fulfill({ json: hardwareFixture });
  });
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page.getByRole("button", { name: "Hardware", exact: true }).click();
  await openComponentSettings(page, "CPU configuration");
  const view = page.locator(".avm-hardware");
  await expect(view.getByRole("row", { name: /^CPU mode / })).toHaveText(
    "CPU modehost-passthroughcustom",
  );
  await expect(
    view.getByRole("row").filter({ hasText: "Cores per cluster" }),
  ).toHaveText("Cores per cluster24");
  await expect(view.getByText("1,3", { exact: true })).toBeVisible();
  await page
    .getByRole("navigation", { name: "Hardware sections" })
    .getByRole("button", { name: /^PCI devices/ })
    .click();
  await expect(
    view.getByText("Saved assignment in another VM", { exact: true }),
  ).toBeVisible();
  await expect(
    view.getByText("Active assignment in another VM", { exact: true }),
  ).toHaveCount(0);
  await expect(
    view.getByText("<img src=x onerror=alert(1)>", { exact: true }),
  ).toBeVisible();
  await expect(view.locator("img")).toHaveCount(0);
  expect(reads).toBe(1);
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.screenshot({ path: "dist/hardware-desktop.png", fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.addStyleTag({
    content: "body {background:#1c1c1c;color:#ececec}",
  });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
  await page.screenshot({
    path: "dist/hardware-dark-mobile.png",
    fullPage: true,
  });
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page.getByRole("combobox", { name: "Settings sections" }).selectOption("Monitoring");
  await expect(
    page.getByRole("checkbox", { name: "Collect local statistics" }),
  ).not.toBeChecked();
});
test("unknown PCI identity is not reported clear of conflicts", async ({
  page,
}) => {
  const vms = structuredClone(hardwareVMs);
  vms[0].saved.pciDevices[0].address = "";
  vms[0].active!.pciDevices[0].address = "";
  await page.route("**/api.php?resource=vms", (r) => r.fulfill({ json: vms }));
  await page.route("**/api.php?resource=hardware", (r) =>
    r.fulfill({
      json: {
        at: hardwareFixture.at,
        cpus: [],
        pci: [],
        warnings: ["PCI inventory is unavailable."],
      },
    }),
  );
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page.getByRole("button", { name: "Hardware", exact: true }).click();
  await page
    .getByRole("navigation", { name: "Hardware sections" })
    .getByRole("button", { name: /^PCI devices/ })
    .click();
  await expect(
    page.getByText("Conflict checks are unavailable for this assignment.", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(
    page.getByText(
      "Some VM assignments are unavailable. Conflict checks are incomplete.",
      { exact: true },
    ),
  ).toBeVisible();
  await expect(
    page.getByText("PCI inventory is unavailable.", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("No overlap found among the available assignments.", {
      exact: true,
    }),
  ).toHaveCount(0);
});
test("hardware catalog is complete in Dutch with no dynamic identifier translation", async ({
  page,
}) => {
  const read = (path: string) =>
    Object.fromEntries(
      fs
        .readFileSync(path, "utf8")
        .trim()
        .split("\n")
        .map((line) => {
          const i = line.indexOf("=");
          return [line.slice(0, i), line.slice(i + 1)];
        }),
    );
  const en = read("web/locales/en_US.txt"),
    nl = read("web/locales/nl_NL.txt");
  expect(Object.keys(en).filter((key) => !nl[key])).toEqual([]);
  const catalog = Object.fromEntries(
    Object.entries(en).map(([key, source]) => [source, nl[key]]),
  );
  catalog["vfio-pci"] = "Must not translate driver";
  await page.route("**/preview.html", (r) =>
    r.fulfill({
      contentType: "text/html",
      body: fs
        .readFileSync("tests/fixtures/preview.html", "utf8")
        .replace("catalog:{}", "catalog:" + JSON.stringify(catalog)),
    }),
  );
  await page.route("**/api.php?resource=vms", (r) =>
    r.fulfill({ json: hardwareVMs }),
  );
  await page.route("**/api.php?resource=hardware", (r) =>
    r.fulfill({ json: hardwareFixture }),
  );
  await page.reload();
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page.getByRole("button", { name: "Hardware", exact: true }).click();
  await openComponentSettings(page, "CPU-configuratie");
  await expect(
    page.getByRole("heading", { name: "CPU-configuratie", exact: true }),
  ).toBeVisible();
  await page
    .getByRole("navigation", { name: "Hardwaresecties" })
    .getByRole("button", { name: /^PCI-apparaten/ })
    .click();
  await expect(
    page.getByText("Opgeslagen toewijzing in een andere VM", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("Must not translate driver", { exact: true }),
  ).toHaveCount(0);
  await page.screenshot({ path: "dist/hardware-dutch.png", fullPage: true });
});

async function enableChanges(page: any) {
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page
    .getByRole("checkbox", { name: "Enable experimental VM changes" })
    .check();
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
}
async function tuningVM(page: any) {
  const active = {
    ...definition,
    ioThreads: [7],
    cpuQuota: 50000,
    cpuPeriod: 100000,
  };
  const saved = {
    ...definition,
    vcpus: 2,
    ioThreads: [9],
    cpuQuota: 25000,
    cpuPeriod: 100000,
    disks: [
      { ...definition.disks[0], source: "/mnt/cache/next/disk.qcow2" },
      { ...definition.disks[0], target: "vdb" },
    ],
  };
  const capabilities = Object.fromEntries(
    [
      "cpu.pin",
      "cpu.iothreadpin",
      "cpu.quota",
      "disk.throttle",
      "nic.link",
    ].map((k) => [k, { available: true, modes: ["live", "both", "config"] }]),
  );
  await page.route("**/api.php?resource=vms", (r) =>
    r.fulfill({
      json: [
        {
          uuid,
          name: "Home services",
          state: "running",
          revision: "tune-one",
          active,
          saved,
          capabilities,
        },
      ],
    }),
  );
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
}
test("targets follow saved or live scope and both requires a shared identity", async ({
  page,
}) => {
  await enableChanges(page);
  await tuningVM(page);
  await page.getByRole("button", { name: "Hardware", exact: true }).click();
  await openComponentSettings(page, "Change configuration");
  await expect(
    page.getByLabel("Target", { exact: true }).locator("option"),
  ).toHaveCount(4);
  await page.getByLabel("Apply mode", { exact: true }).selectOption("config");
  await expect(
    page.getByLabel("Target", { exact: true }).locator("option"),
  ).toHaveCount(2);
  await page
    .getByLabel("Operation", { exact: true })
    .selectOption("cpu.iothreadpin");
  await expect(page.getByLabel("Target", { exact: true })).toHaveValue("7");
  await page.getByLabel("Apply mode", { exact: true }).selectOption("config");
  await expect(page.getByLabel("Target", { exact: true })).toHaveValue("9");
  await page.getByLabel("Apply mode", { exact: true }).selectOption("both");
  await expect(
    page.getByRole("button", { name: "Review change", exact: true }),
  ).toBeDisabled();
  await expect(
    page.getByText(
      "No compatible target exists in every selected configuration.",
      { exact: true },
    ),
  ).toBeVisible();
  await page.getByRole("button", { name: "Disks", exact: true }).click();
  await openComponentSettings(page, "Disk I/O limit");
  await page
    .getByText("Active and saved configuration", { exact: true })
    .click();
  await expect(
    page.getByRole("cell", { name: "/mnt/cache/next/disk.qcow2", exact: true }),
  ).toBeVisible();
  const throttle = page.getByRole("region", {
    name: "Disk I/O limit",
    exact: true,
  });
  await throttle.getByLabel("Apply mode", { exact: true }).selectOption("both");
  await expect(
    throttle.getByRole("button", { name: "Review change", exact: true }),
  ).toBeDisabled();
  await expect(
    throttle.getByText(
      "The selected device must have a matching identity in both the active and saved configurations.",
    ),
  ).toBeVisible();
  await throttle
    .getByLabel("Apply mode", { exact: true })
    .selectOption("config");
  await expect(
    throttle.getByRole("button", { name: "Review change", exact: true }),
  ).toBeEnabled();
  await deviceChoice(page, "Storage", "vdb").click();
  await openComponentSettings(page, "Disk I/O limit");
  await expect(
    page.getByRole("heading", { name: "vdb", exact: true }),
  ).toBeVisible();
  await expect(throttle.getByLabel("Apply mode", { exact: true })).toHaveValue(
    "config",
  );
  await page.screenshot({
    path: "dist/storage-comparison.png",
    fullPage: true,
  });
});
test("editing during and after review invalidates approval, with no stale submission", async ({
  page,
}) => {
  await enableChanges(page);
  await tuningVM(page);
  await page.getByRole("button", { name: "Hardware", exact: true }).click();
  await openComponentSettings(page, "Change configuration");
  await page.getByLabel("Operation", { exact: true }).selectOption("cpu.quota");
  await expect(page.getByLabel("Target", { exact: true })).toBeHidden();
  let release: (() => void) | undefined;
  let requests = 0,
    submits = 0;
  let expired = false;
  await page.route("**/api.php", async (route) => {
    const body = JSON.parse(
      new URLSearchParams(route.request().postData() || "").get("payload") ||
        "{}",
    );
    if (body.action === "submit") {
      submits++;
      return route.fulfill({ json: { id: "unexpected" } });
    }
    if (body.action !== "plan") return route.fallback();
    requests++;
    if (requests === 1)
      await new Promise<void>((resolve) => {
        release = resolve;
      });
    return route.fulfill({
      json: {
        id: "quota-preview-fixture",
        change: body.change,
        expires: new Date(
          Date.now() + (expired ? -1000 : 120000),
        ).toISOString(),
        beforeScopes: {
          live: { value: "50000", extra: "100000" },
          config: { value: "25000", extra: "100000" },
        },
      },
    });
  });
  await page.getByLabel("Apply mode", { exact: true }).selectOption("both");
  await page
    .getByLabel("CPU quota in microseconds", { exact: true })
    .fill("60000");
  await page
    .getByRole("button", { name: "Review change", exact: true })
    .click();
  await expect.poll(() => requests).toBe(1);
  await page
    .getByLabel("CPU quota in microseconds", { exact: true })
    .fill("70000");
  const firstResponse = page.waitForResponse(
    (r) => r.request().method() === "POST",
  );
  release!();
  await firstResponse;
  await expect.poll(() => page.locator(".avm-preview").textContent()).toBe("");
  await page
    .getByRole("button", { name: "Review change", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "Apply reviewed change", exact: true }),
  ).toBeVisible();
  await expect(page.locator(".avm-preview")).toContainText("70000");
  await expect(page.locator(".avm-preview")).toContainText("25000 / 100000");
  await page.screenshot({ path: "dist/tuning-review.png", fullPage: true });
  await page
    .getByLabel("CPU period in microseconds", { exact: true })
    .fill("200000");
  await expect(
    page.getByRole("button", { name: "Apply reviewed change", exact: true }),
  ).toHaveCount(0);
  expired = true;
  await page
    .getByRole("button", { name: "Review change", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Apply reviewed change", exact: true })
    .click();
  await expect(
    page.getByText("Review expired. Review the change again.", { exact: true }),
  ).toBeVisible();
  expect(submits).toBe(0);
});
test("switching operation while a review is pending discards its response", async ({
  page,
}) => {
  await enableChanges(page);
  await tuningVM(page);
  await page.getByRole("button", { name: "Hardware", exact: true }).click();
  await openComponentSettings(page, "Change configuration");
  let release: (() => void) | undefined;
  let started = false;
  await page.route("**/api.php", async (route) => {
    const body = JSON.parse(
      new URLSearchParams(route.request().postData() || "").get("payload") ||
        "{}",
    );
    if (body.action !== "plan") return route.fallback();
    started = true;
    await new Promise<void>((resolve) => {
      release = resolve;
    });
    return route.fulfill({
      json: {
        id: "pin-preview-fixture",
        change: body.change,
        expires: new Date(Date.now() + 120000).toISOString(),
        beforeScopes: { live: { value: "0-3" } },
      },
    });
  });
  await page.getByLabel("Host CPU set", { exact: true }).fill("0-1");
  await page
    .getByRole("button", { name: "Review change", exact: true })
    .click();
  await expect.poll(() => started).toBe(true);
  await page.getByLabel("Operation", { exact: true }).selectOption("cpu.quota");
  const response = page.waitForResponse((r) => r.request().method() === "POST");
  release!();
  await response;
  await expect(
    page.getByLabel("CPU quota in microseconds", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Apply reviewed change", exact: true }),
  ).toHaveCount(0);
});

async function networkVM(
  page: Page,
  options: {
    direct?: boolean;
    activeSlots?: string[];
    savedSlots?: string[];
  } = {},
) {
  const card = {
    mac: "02:11:22:33:44:55",
    type: "bridge",
    bridge: "br0",
    model: "virtio",
    link: "down",
    address: "0000:01:00.0",
    detachable: true,
  };
  const active = {
    ...definition,
    nicSlots: options.activeSlots ?? ["0000:02:00.0", "0000:03:00.0"],
    nics: [
      card,
      { ...card, mac: "02:11:22:33:44:56", type: "direct", detachable: false },
    ],
  };
  const saved = {
    ...definition,
    nicSlots: options.savedSlots ?? ["0000:03:00.0", "0000:04:00.0"],
    nics: [
      card,
      { ...card, mac: "02:11:22:33:44:57", address: "0000:05:00.0" },
    ],
  };
  const directNIC = {
    ...card,
    type: "direct",
    bridge: "",
    hostDevice: "bond0",
    detachable: false,
  };
  if (options.direct) {
    active.nics = [directNIC];
    saved.nics = [directNIC];
  }
  await page.route("**/api.php?resource=vms", (r) =>
    r.fulfill({
      json: [
        {
          uuid,
          name: "Home services",
          state: "running",
          revision: "network-one",
          active,
          saved,
          capabilities: {
            "nic.bridge": {
              available: false,
              modes: null,
              reason:
                "This adapter requires a full stop/start to change its network.",
            },
            "nic.source": { available: true, modes: ["config"] },
            ...Object.fromEntries(
              ["nic.attach", "nic.detach", "nic.link"].map((k) => [
                k,
                { available: true, modes: ["live", "both", "config"] },
              ]),
            ),
          },
        },
      ],
    }),
  );
  await page.route("**/api.php?resource=networks", (r) =>
    r.fulfill({
      json: {
        interfaces: [
          { name: "br0", index: 5, bridge: true, accessVLAN: true },
          {
            name: "bond0.23",
            index: 9,
            direct: true,
            vlan: 23,
            parent: "bond0",
          },
          { name: "eth0", index: 6, bridge: false },
        ],
      },
    }),
  );
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page.getByRole("button", { name: "Network", exact: true }).click();
}
test("network adapters require a real bridge and common prepared slots, with immutable review", async ({
  page,
}) => {
  await enableChanges(page);
  await networkVM(page);
  await deviceChoice(page, "Network", "Add network adapter").click();
  const review = page.getByRole("button", {
    name: "Review adapter change",
    exact: true,
  });
  await expect(review).toBeDisabled();
  const dest = page.getByLabel("Destination network", { exact: true });
  await expect(dest.locator("option")).toHaveText([
    "Select a destination network",
    "br0 · Bridge",
    "bond0.23 · VLAN 23 · bond0",
  ]);
  await dest.selectOption("br0");
  await page
    .getByLabel("Adapter apply mode", { exact: true })
    .selectOption("both");
  await expect(
    page.getByLabel("Guest PCI address", { exact: true }).locator("option"),
  ).toHaveCount(1);
  await expect(
    page.getByLabel("Guest PCI address", { exact: true }),
  ).toHaveValue("0000:03:00.0");
  await page
    .getByRole("button", { name: "Generate MAC address", exact: true })
    .click();
  await expect(page.getByLabel("MAC address", { exact: true })).toHaveValue(
    /^02(:[0-9a-f]{2}){5}$/,
  );
  await page
    .getByLabel("MAC address", { exact: true })
    .fill("02:22:33:44:55:66");
  let submitted: any;
  let change: any;
  let expired = false;
  let mismatch = false;
  await page.route("**/api.php", async (r) => {
    const body = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload") || "{}",
    );
    if (body.action === "submit") {
      submitted = body;
      return r.fulfill({ json: { id: "network-task" } });
    }
    if (body.action !== "plan") return r.fallback();
    change = body.change;
    return r.fulfill({
      json: {
        id: "network-preview",
        change: mismatch ? { ...change, target: "02:00:00:00:00:99" } : change,
        expires: new Date(
          Date.now() + (expired ? -1000 : 120000),
        ).toISOString(),
        beforeScopes: {
          live: { value: "absent" },
          config: { value: "absent" },
        },
      },
    });
  });
  await review.click();
  const apply = page.getByRole("button", {
    name: "Apply reviewed adapter change",
    exact: true,
  });
  await expect(apply).toBeVisible();
  expect(change).toEqual({
    vmId: uuid,
    kind: "nic.attach",
    mode: "both",
    target: "02:22:33:44:55:66",
    value: "br0",
    extra: "0000:03:00.0",
    linkState: "up",
  });
  await expect(
    page.locator(".avm-preview").filter({ hasText: "Reviewed change" }),
  ).toContainText("Link stateup");
  await page.screenshot({
    path: "dist/network-adapter-review.png",
    fullPage: true,
  });
  await page
    .getByLabel("MAC address", { exact: true })
    .fill("02:22:33:44:55:67");
  await expect(apply).toHaveCount(0);
  expired = true;
  await review.click();
  await apply.click();
  await expect(
    page.getByText("Review expired. Review the change again.", { exact: true }),
  ).toBeVisible();
  expect(submitted).toBeUndefined();
  expired = false;
  mismatch = true;
  await review.click();
  await expect(page.getByRole("status")).toContainText("does not match");
  await expect(apply).toHaveCount(0);
  mismatch = false;
  await review.click();
  await apply.click();
  expect(submitted).toEqual({
    action: "submit",
    planId: "network-preview",
    key: "network-preview",
  });
  await expect(page.getByRole("status")).toContainText("Task submitted");
});
test("network removal excludes unsupported devices and follows active versus saved scope", async ({
  page,
}) => {
  await enableChanges(page);
  await networkVM(page);
  await deviceChoice(page, "Network", "02:11:22:33:44:56").click();
  await openComponentSettings(page, "Remove network adapter");
  await expect(
    page.getByRole("button", { name: "Review adapter change", exact: true }),
  ).toBeDisabled();
  await deviceChoice(page, "Network", "02:11:22:33:44:57").click();
  await openComponentSettings(page, "Remove network adapter");
  await expect(
    page.getByLabel("Adapter apply mode", { exact: true }),
  ).toHaveValue("config");
  await expect(
    page.getByRole("button", { name: "Review adapter change", exact: true }),
  ).toBeEnabled();
  await expect(
    page.getByLabel("Adapter apply mode").locator("option"),
  ).toHaveCount(1);
  await deviceChoice(page, "Network", "02:11:22:33:44:55").click();
  await openComponentSettings(page, "Remove network adapter");
  await page
    .getByLabel("Adapter apply mode", { exact: true })
    .selectOption("both");
  let release: () => void;
  let requested = false;
  await page.route("**/api.php", async (r) => {
    const body = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload") || "{}",
    );
    if (body.action !== "plan") return r.fallback();
    expect(body.change).toEqual({
      vmId: uuid,
      kind: "nic.detach",
      networkType: "bridge",
      mode: "both",
      target: "02:11:22:33:44:55",
      value: "br0",
      extra: "0000:01:00.0",
    });
    requested = true;
    await new Promise<void>((resolve) => (release = resolve));
    return r.fulfill({
      json: {
        id: "remove-network-preview",
        change: body.change,
        expires: new Date(Date.now() + 120000).toISOString(),
        beforeScopes: {
          live: { value: "present" },
          config: { value: "present" },
        },
      },
    });
  });
  await page
    .getByRole("button", { name: "Review adapter change", exact: true })
    .click();
  await expect.poll(() => requested).toBe(true);
  await deviceChoice(page, "Network", "Add network adapter").click();
  const response = page.waitForResponse((r) => r.request().method() === "POST");
  release!();
  await response;
  await expect(
    page.getByRole("button", {
      name: "Apply reviewed adapter change",
      exact: true,
    }),
  ).toHaveCount(0);
});

async function diskVM(page: any) {
  const disk = {
    target: "vdb",
    source: "/mnt/ssd/domains/data.img",
    format: "raw",
    bus: "virtio",
    address: "0000:01:00.0",
    detachable: true,
    readOnly: false,
    backing: false,
  };
  await page.route("**/api.php?resource=disk-device", async (r) => {
    const change = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload") || "{}",
    );
    return r.fulfill({ json: { change, revision: "disk-1", available: true } });
  });
  await page.route("**/api.php?resource=vms", (r) =>
    r.fulfill({
      json: [
        {
          uuid,
          name: "Storage test VM",
          state: "running",
          revision: "full-1",
          diskDeviceRevision: "disk-1",
          active: {
            ...definition,
            memoryKiB: 4 * 1024 * 1024,
            diskSlots: ["0000:02:00.0", "0000:03:00.0"],
            diskTargets: ["vdc", "vdd"],
            disks: [definition.disks[0], disk],
          },
          saved: {
            ...definition,
            diskSlots: ["0000:03:00.0", "0000:00:05.0"],
            diskTargets: ["vdd", "vde"],
            disks: [
              definition.disks[0],
              disk,
              {
                ...disk,
                target: "vdc",
                source: "/mnt/ssd/domains/saved.img",
                address: "0000:02:00.0",
              },
            ],
          },
          capabilities: {
            "disk.attach": {
              available: true,
              modes: ["live", "both", "config"],
            },
            "disk.detach": {
              available: true,
              modes: ["live", "both", "config"],
            },
          },
        },
      ],
    }),
  );
  await openInventory(page);
  await page
    .getByRole("button", { name: "Storage test VM", exact: true })
    .click();
  await page.getByRole("button", { name: "Disks", exact: true }).click();
}
test("disk review checks shared target and slot and retains immutable image details", async ({
  page,
}) => {
  await enableChanges(page);
  await diskVM(page);
  await deviceChoice(page, "Storage", "Attach virtual disk").click();
  await page
    .getByLabel("Disk apply mode", { exact: true })
    .selectOption("both");
  await expect(
    page.getByLabel("Disk target", { exact: true }).locator("option"),
  ).toHaveCount(3);
  await expect(page.getByLabel("Disk target", { exact: true })).toHaveValue(
    "vdd",
  );
  await expect(
    page.getByLabel("Disk PCI address", { exact: true }),
  ).toHaveValue("0000:03:00.0");
  await page
    .getByLabel("Image path", { exact: true })
    .fill("/mnt/ssd/domains/new & data.img");
  let change: any, submitted: any;
  let expire = false,
    mismatch = false;
  await page.route("**/api.php", async (r) => {
    const body = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload") || "{}",
    );
    if (body.action === "submit") {
      submitted = body;
      return r.fulfill({ json: { id: "disk-job" } });
    }
    if (body.action !== "plan") return r.fallback();
    change = body.change;
    return r.fulfill({
      json: {
        id: "disk-preview",
        change: mismatch ? { ...change, format: "qcow2" } : change,
        expires: new Date(Date.now() + (expire ? -1000 : 120000)).toISOString(),
        beforeScopes: {
          live: { value: "absent" },
          config: { value: "absent" },
        },
      },
    });
  });
  const review = page.getByRole("button", {
      name: "Review disk change",
      exact: true,
    }),
    apply = page.getByRole("button", {
      name: "Apply reviewed disk change",
      exact: true,
    });
  await review.click();
  await expect(apply).toBeVisible();
  expect(change).toEqual({
    vmId: uuid,
    kind: "disk.attach",
    mode: "both",
    target: "vdd",
    value: "/mnt/ssd/domains/new & data.img",
    format: "raw",
    extra: "0000:03:00.0",
  });
  await page.screenshot({
    path: "dist/disk-device-review.png",
    fullPage: true,
  });
  await page
    .getByLabel("Image path", { exact: true })
    .fill("/mnt/ssd/domains/new.img");
  await expect(apply).toHaveCount(0);
  expire = true;
  await review.click();
  await apply.click();
  expect(submitted).toBeUndefined();
  await expect(
    page.getByText("Review expired. Review the change again.", { exact: true }),
  ).toBeVisible();
  expire = false;
  mismatch = true;
  await review.click();
  await expect(page.getByRole("status")).toContainText("does not match");
  await expect(apply).toHaveCount(0);
  mismatch = false;
  await review.click();
  await apply.click();
  expect(submitted).toEqual({
    action: "submit",
    planId: "disk-preview",
    key: "disk-preview",
  });
});
test("disk removal preserves saved scope differences and discards delayed review", async ({
  page,
}) => {
  await enableChanges(page);
  await diskVM(page);
  await deviceChoice(page, "Storage", "vda").click();
  await openComponentSettings(page, "Detach virtual disk");
  await expect(
    page.getByRole("button", { name: "Review disk change", exact: true }),
  ).toBeDisabled();
  await deviceChoice(page, "Storage", "vdc").click();
  await openComponentSettings(page, "Detach virtual disk");
  await expect(page.getByLabel("Disk apply mode", { exact: true })).toHaveValue(
    "config",
  );
  await expect(
    page.getByRole("button", { name: "Review disk change", exact: true }),
  ).toBeEnabled();
  await expect(
    page.getByLabel("Disk apply mode", { exact: true }).locator("option"),
  ).toHaveCount(1);
  await expect(
    page.getByText(/This disk is absent from the running VM/),
  ).toBeVisible();
  await deviceChoice(page, "Storage", "vdb").click();
  await openComponentSettings(page, "Detach virtual disk");
  await page
    .getByLabel("Disk apply mode", { exact: true })
    .selectOption("both");
  let release: () => void;
  let requested = false;
  await page.route("**/api.php", async (r) => {
    const body = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload") || "{}",
    );
    if (body.action !== "plan") return r.fallback();
    expect(body.change).toEqual({
      vmId: uuid,
      kind: "disk.detach",
      mode: "both",
      target: "vdb",
      value: "/mnt/ssd/domains/data.img",
      format: "raw",
      extra: "0000:01:00.0",
    });
    requested = true;
    await new Promise<void>((resolve) => (release = resolve));
    return r.fulfill({
      json: {
        id: "remove-disk",
        change: body.change,
        expires: new Date(Date.now() + 120000).toISOString(),
        beforeScopes: {
          live: { value: "present" },
          config: { value: "present" },
        },
      },
    });
  });
  await page
    .getByRole("button", { name: "Review disk change", exact: true })
    .click();
  await expect.poll(() => requested).toBe(true);
  await deviceChoice(page, "Storage", "Attach virtual disk").click();
  const response = page.waitForResponse((r) => r.request().method() === "POST");
  release!();
  await response;
  await expect(
    page.getByRole("button", {
      name: "Apply reviewed disk change",
      exact: true,
    }),
  ).toHaveCount(0);
});

test("a fixed disk slot offers only the next start and rejects a referenced image before review", async ({
  page,
}) => {
  await enableChanges(page);
  await diskVM(page);
  await deviceChoice(page, "Storage", "Attach virtual disk").click();
  await page
    .getByLabel("Disk PCI address", { exact: true })
    .selectOption("0000:00:05.0");
  const mode = page.getByLabel("Disk apply mode", { exact: true });
  await expect(mode).toHaveValue("config");
  await expect(mode.locator("option")).toHaveCount(1);
  await expect(
    page.getByText(
      /This target or PCI slot is unavailable for live attachment/,
    ),
  ).toContainText("full stop and start");
  await page.route("**/api.php?resource=disk-device", (r) => {
    const change = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload")!,
    );
    return r.fulfill({
      json: {
        change,
        available: false,
        reason:
          "the image is referenced by another disk or recovery point: nightly",
      },
    });
  });
  await page
    .getByLabel("Image path", { exact: true })
    .fill("/mnt/ssd/domains/held.qcow2");
  await expect(page.getByText(/recovery point: nightly/)).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Review disk change", exact: true }),
  ).toBeDisabled();
});

test("choosing a QCOW2 file fills its format and drops an older storage check", async ({
  page,
}) => {
  await mockHostPathPicker(page);
  await enableChanges(page);
  await diskVM(page);
  await deviceChoice(page, "Storage", "Attach virtual disk").click();
  let complete: () => void;
  let started = false;
  await page.route("**/api.php?resource=disk-device", async (route) => {
    const change = JSON.parse(
      new URLSearchParams(route.request().postData() || "").get("payload")!,
    );
    if (change.value.endsWith("selected.qcow2")) {
      started = true;
      await new Promise<void>((resolve) => (complete = resolve));
      return route.fulfill({
        json: { change, revision: "disk-1", available: true },
      });
    }
    return route.fulfill({
      json: { change, available: false, reason: "Image unavailable" },
    });
  });
  await page.getByLabel("Image path", {exact: true}).click();
  await page.getByRole("button", { name: "selected.qcow2" }).click();
  await expect(page.getByLabel("Image format", { exact: true })).toHaveValue(
    "qcow2",
  );
  const path = page.getByLabel("Image path", { exact: true });
  await expect(path).toHaveValue("/mnt/ssd/domains/selected.qcow2");
  await expect.poll(() => started).toBe(true);
  await path.fill("/mnt/ssd/domains/missing.qcow2");
  await expect(
    page.getByText("Image unavailable", { exact: true }),
  ).toBeVisible();
  const response = page.waitForResponse((r) =>
    r.url().endsWith("resource=disk-device"),
  );
  complete!();
  await response;
  await expect(
    page.getByRole("button", { name: "Review disk change", exact: true }),
  ).toBeDisabled();
  await expect(
    page.getByText("Image unavailable", { exact: true }),
  ).toBeVisible();
});

test("snapshot timeline is explicit, read-only and keeps unknown records visible", async ({
  page,
}) => {
  let reads = 0,
    mutations = 0;
  await page.route("**/api.php*", async (route) => {
    if (route.request().method() === "POST") {
      mutations++;
      return route.fallback();
    }
    const url = new URL(route.request().url());
    if (url.searchParams.get("resource") !== "snapshots")
      return route.fallback();
    reads++;
    expect(url.searchParams.get("vmId")).toBe(uuid);
    return route.fulfill({
      json: {
        vmId: uuid,
        vmRevision: "one",
        revision: "catalogue",
        observedAt: "2026-11-14T12:00:00Z",
        complete: false,
        warnings: [
          "Native catalogue identity is based on the VM name. Verify it before recovery.",
        ],
        entries: [
          {
            id: "one",
            name: "Before update <img src=x>",
            description: "Known disk checkpoint",
            parent: "Base",
            source: "native",
            identity: "name",
            created: "2026-11-12T10:00:00Z",
            state: "disk-snapshot",
            capture: "disk_only",
            recognized: true,
            warnings: ["Some referenced files are unavailable."],
            files: [
              {
                path: "/mnt/pool/top.qcow2",
                target: "vda",
                role: "overlay",
                format: "qcow2",
                available: true,
                allocatedBytes: 4096,
                usedByVM: ["config"],
              },
              {
                path: "/mnt/pool/base.raw",
                target: "vda",
                role: "backing",
                available: false,
                usedByVM: [],
              },
            ],
          },
          {
            id: "two",
            name: "Future storage snapshot",
            description: "",
            source: "libvirt",
            identity: "uuid",
            capture: "unknown",
            recognized: false,
            warnings: ["Snapshot metadata uses an unsupported format."],
            files: [],
          },
        ],
      },
    });
  });
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  expect(reads).toBe(0);
  await page.getByRole("button", { name: "Snapshots", exact: true }).click();
  await expect(
    page
      .getByRole("status")
      .filter({ hasText: "Snapshot inventory is incomplete" }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", {
      name: "Before update <img src=x>",
      exact: true,
    }),
  ).toBeVisible();
  await page
    .getByText("Snapshot files and consistency", { exact: true })
    .click();
  await expect(
    page.getByText("/mnt/pool/base.raw", { exact: true }),
  ).toBeVisible();
  await recoveryChoice(
    page,
    "Snapshot timeline",
    /^Future storage snapshot/,
  ).click();
  await expect(
    page.getByRole("heading", { name: "Future storage snapshot", exact: true }),
  ).toBeVisible();
  await expect(
    page
      .getByText("Unknown snapshot format. Recovery actions remain disabled.", {
        exact: true,
      })
      .first(),
  ).toBeVisible();
  await expect(
    page.getByText("/mnt/pool/base.raw", { exact: true }),
  ).toHaveCount(0);
  await expect(page.locator("#avm-root img")).toHaveCount(0);
  expect(mutations).toBe(0);
  expect(reads).toBe(1);
  await page.screenshot({ path: "dist/snapshot-timeline.png", fullPage: true });
});

test("snapshot response for another VM is discarded", async ({ page }) => {
  await page.route("**/api.php?*resource=snapshots*", (route) =>
    route.fulfill({
      json: { vmId: "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee", entries: [] },
    }),
  );
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page.getByRole("button", { name: "Snapshots", exact: true }).click();
  await expect(
    page.getByText("Snapshot response belongs to another VM.", { exact: true }),
  ).toBeVisible();
});

test("backup inventory loads explicitly and separates completion from integrity", async ({
  page,
}) => {
  let reads = 0,
    mutations = 0;
  await page.route("**/api.php*", async (route) => {
    if (route.request().method() === "POST") {
      mutations++;
      return route.fallback();
    }
    const url = new URL(route.request().url());
    if (url.searchParams.get("resource") !== "backups") return route.fallback();
    reads++;
    expect(url.searchParams.has("vmId")).toBe(false);
    return route.fulfill({
      json: {
        configured: true,
        directory: "/mnt/data-pool/backups",
        observedAt: "2026-11-15T10:00:00Z",
        sets: [
          {
            id: "a".repeat(32),
            vmId: uuid,
            vmName: "Linux test <img src=x>",
            status: "completed",
            created: "2026-11-15T09:00:00Z",
            mode: "stopped-full",
            consistency: "shutdown",
            storedBytes: 2048,
          },
          {
            id: "b".repeat(32),
            vmId: uuid,
            vmName: "Interrupted test",
            status: "incomplete",
            mode: "live-disks",
            consistency: "crash",
            storedBytes: 4096,
          },
          { id: "c".repeat(32), status: "invalid", storedBytes: 0 },
        ],
      },
    });
  });
  expect(reads).toBe(0);
  await page
    .getByRole("navigation", { name: "Advanced VM navigation" })
    .getByRole("button", { name: "Backup center", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "Linux test <img src=x>", exact: true }),
  ).toBeVisible();
  for (const [name, status] of [
    [/^Linux test/, "Completed set"],
    [/^Interrupted test/, "Incomplete set"],
    [/^cccc/, "Invalid metadata"],
  ] as const) {
    await recoveryChoice(page, "Backup sets", name).click();
    await expect(page.getByRole("article")).toContainText(status);
    await page
      .getByText("Backup contents and verification", { exact: true })
      .click();
    await expect(
      page.getByText("Not checked in this view", { exact: true }),
    ).toBeVisible();
  }
  await expect(page.locator("#avm-root img")).toHaveCount(0);
  expect(mutations).toBe(0);
  expect(reads).toBe(1);
  await page.screenshot({ path: "dist/backup-inventory.png", fullPage: true });
});
test("VM backup inventory validates identity and handles unconfigured storage", async ({
  page,
}) => {
  let mismatch = false;
  await page.route("**/api.php?*resource=backups*", (route) => {
    expect(new URL(route.request().url()).searchParams.get("vmId")).toBe(uuid);
    return route.fulfill({
      json: {
        configured: false,
        directory: "",
        vmId: mismatch ? "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee" : uuid,
        sets: [],
      },
    });
  });
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("button", { name: "VM backups", exact: true })
    .last()
    .click();
  await expect(
    page.getByText("Select a backup directory in Storage settings.", {
      exact: true,
    }),
  ).toBeVisible();
  mismatch = true;
  await page
    .getByRole("button", { name: "Refresh backup sets", exact: true })
    .click();
  await expect(
    page.getByText("Backup response belongs to another selection.", {
      exact: true,
    }),
  ).toBeVisible();
});

test("backup integrity review submits one background task without enabling VM changes", async ({
  page,
}) => {
  const setId = "a".repeat(32),
    planId = "b".repeat(32);
  let reviewCount = 0,
    submitCount = 0;
  const tasks: any[] = [];
  await page.route("**/api.php*", async (route) => {
    const req = route.request();
    if (req.method() === "POST") {
      const params = new URLSearchParams(req.postData() || "");
      expect(params.get("csrf_token")).toBe("fixture-token");
      const body = JSON.parse(params.get("payload") || "{}");
      if (body.action === "backup.verify.plan") {
        reviewCount++;
        expect(body.change).toEqual({
          kind: "backup.verify",
          mode: "verify",
          vmId: uuid,
          target: setId,
          value: "",
        });
        return route.fulfill({
          json: {
            id: planId,
            change: body.change,
            expires: new Date(Date.now() + 120000).toISOString(),
          },
        });
      }
      if (body.action === "backup.verify.submit") {
        submitCount++;
        expect(body.planId).toBe(planId);
        expect(body.key).toBe(planId);
        tasks.push({
          id: "job-check",
          state: "succeeded",
          stage: "integrity_checked",
          code: "INTEGRITY_CHECKED",
          plan: { change: { kind: "backup.verify", vmId: uuid } },
        });
        return route.fulfill({ json: tasks[0] });
      }
      throw new Error("Unexpected mutation " + body.action);
    }
    const resource = new URL(req.url()).searchParams.get("resource");
    if (resource === "tasks") return route.fulfill({ json: tasks });
    if (resource === "backups")
      return route.fulfill({
        json: {
          configured: true,
          directory: "/mnt/pool/backups",
          observedAt: new Date().toISOString(),
          sets: [
            {
              id: setId,
              vmId: uuid,
              vmName: "Synthetic backup",
              status: "completed",
              storedBytes: 17,
            },
          ],
        },
      });
    return route.fallback();
  });
  await page.route("**/api.php?resource=settings", (r) =>
    r.fulfill({
      json: {
        enabled: true,
        allowChanges: false,
        stateDirectory: "/mnt/fast/state",
        organization: {},
      },
    }),
  );
  await page.reload();
  await page
    .getByRole("navigation", { name: "Advanced VM navigation" })
    .getByRole("button", { name: "Backup center", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "Start integrity check", exact: true }),
  ).toHaveCount(0);
  await openComponentSettings(page, "Backup integrity check");
  await page
    .getByRole("button", { name: "Review integrity check", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Start integrity check", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "Backup integrity check", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText(
      "All declared backup sizes and checksums matched. VM restore has not been tested.",
      { exact: true },
    ),
  ).toBeVisible();
  expect(reviewCount).toBe(1);
  expect(submitCount).toBe(1);
});
test("integrity review for a different set cannot be submitted", async ({
  page,
}) => {
  await page.route("**/api.php*", async (route) => {
    if (route.request().method() === "POST") {
      const body = JSON.parse(
        new URLSearchParams(route.request().postData() || "").get("payload") ||
          "{}",
      );
      expect(body.action).toBe("backup.verify.plan");
      return route.fulfill({
        json: {
          id: "b".repeat(32),
          expires: new Date(Date.now() + 120000).toISOString(),
          change: { ...body.change, target: "c".repeat(32) },
        },
      });
    }
    if (
      new URL(route.request().url()).searchParams.get("resource") === "backups"
    )
      return route.fulfill({
        json: {
          configured: true,
          directory: "/mnt/pool/backups",
          observedAt: new Date().toISOString(),
          sets: [
            {
              id: "a".repeat(32),
              vmId: uuid,
              status: "completed",
              storedBytes: 17,
            },
          ],
        },
      });
    return route.fallback();
  });
  await page.route("**/api.php?resource=settings", (r) =>
    r.fulfill({
      json: {
        enabled: true,
        allowChanges: false,
        stateDirectory: "/mnt/fast/state",
        organization: {},
      },
    }),
  );
  await page.reload();
  await page
    .getByRole("navigation", { name: "Advanced VM navigation" })
    .getByRole("button", { name: "Backup center", exact: true })
    .click();
  await openComponentSettings(page, "Backup integrity check");
  await page
    .getByRole("button", { name: "Review integrity check", exact: true })
    .click();
  await expect(
    page.getByText("Integrity review does not match the selected set.", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Start integrity check", exact: true }),
  ).toHaveCount(0);
});

test("stopped backup review binds VM destination and one task", async ({
  page,
}) => {
  const planId = "c".repeat(32);
  const tasks: any[] = [];
  let creates = 0;
  await page.route("**/api.php*", async (route) => {
    const req = route.request();
    const resource = new URL(req.url()).searchParams.get("resource");
    if (req.method() === "POST") {
      const form = new URLSearchParams(req.postData() || "");
      expect(form.get("csrf_token")).toBe("fixture-token");
      const b = JSON.parse(form.get("payload") || "{}");
      if (b.action === "plan") {
        expect(b.change).toEqual({
          kind: "backup.complete",
          mode: "stopped-full",
          vmId: uuid,
          target: "",
          value: "",
        });
        return route.fulfill({
          json: {
            id: planId,
            change: b.change,
            before: { repository: "/mnt/bulk/backups", bytes: "32214362624" },
            expires: new Date(Date.now() + 120000).toISOString(),
          },
        });
      }
      if (b.action === "submit") {
        expect(b.planId).toBe(planId);
        expect(b.key).toBe(planId);
        creates++;
        tasks.push({
          id: "backup-job",
          state: "running",
          stage: "backup_copy_disk_00",
          plan: { id: planId, change: { kind: "backup.complete", vmId: uuid } },
        });
        return route.fulfill({ json: tasks[0] });
      }
      throw new Error("Unexpected backup request " + b.action);
    }
    if (resource === "settings")
      return route.fulfill({
        json: {
          enabled: true,
          allowChanges: true,
          stateDirectory: "/mnt/fast/state",
          backupDirectory: "/mnt/bulk/backups",
          organization: {},
        },
      });
    if (resource === "vms")
      return route.fulfill({
        json: [
          {
            uuid,
            name: "Stopped fixture",
            state: "shut off",
            revision: "fixture",
            saved: definition,
            capabilities: {},
          },
        ],
      });
    if (resource === "tasks") return route.fulfill({ json: tasks });
    return route.fallback();
  });
  await page.reload();
  await page
    .getByRole("button", { name: "Stopped fixture", exact: true })
    .click();
  await page
    .getByRole("main")
    .getByRole("button", { name: "VM backups", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "Create stopped VM backup", exact: true }),
  ).toHaveCount(0);
  await page
    .getByRole("button", { name: "Review stopped VM backup", exact: true })
    .click();
  await expect(
    page.getByRole("status").filter({ hasText: "/mnt/bulk/backups" }),
  ).toContainText("32214362624");
  await page
    .getByRole("button", { name: "Create stopped VM backup", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "Stopped VM backup", exact: true }),
  ).toBeVisible();
  expect(creates).toBe(1);
});
test("running VM and disabled changes cannot begin stopped backup", async ({
  page,
}) => {
  await page.route("**/api.php?resource=settings", (r) =>
    r.fulfill({
      json: {
        enabled: true,
        allowChanges: false,
        backupDirectory: "/mnt/bulk/backups",
        stateDirectory: "/mnt/fast/state",
        organization: {},
      },
    }),
  );
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("main")
    .getByRole("button", { name: "VM backups", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "Review stopped VM backup", exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "Review live backup", exact: true }),
  ).toBeDisabled();
  await expect(
    page.getByText(
      "Enable experimental changes in Settings to run this operation.",
      { exact: true },
    ).first(),
  ).toBeVisible();
});

for (const [mode, original] of [
  ["stopped-full", false],
  ["live-disks", false],
  ["stopped-full", true],
] as const)
  test(
    mode +
      (original ? " original" : " isolated") +
      " recovery staging review preserves backup identity and destination",
    async ({ page }) => {
      const setId = "e".repeat(32),
        planId = "f".repeat(32);
      let submitted = false;
      const tasks: any[] = [];
      await page.route("**/api.php*", async (route) => {
        const req = route.request();
        const resource = new URL(req.url()).searchParams.get("resource");
        if (req.method() === "POST") {
          const form = new URLSearchParams(req.postData() || "");
          expect(form.get("csrf_token")).toBe("fixture-token");
          const b = JSON.parse(form.get("payload") || "{}");
          if (b.action === "plan") {
            expect(b.change).toEqual({
              kind: "restore.stage",
              mode: original ? "original-identity" : "isolated-validation",
              vmId: uuid,
              target: setId,
              value: "",
            });
            return route.fulfill({
              json: {
                id: planId,
                change: b.change,
                before: {
                  directory: "/mnt/fast/restore/restore-" + planId,
                  newVM: original
                    ? uuid
                    : "11111111-2222-4333-8444-555555555555",
                },
                expires: new Date(Date.now() + 120000).toISOString(),
              },
            });
          }
          if (b.action === "submit") {
            expect(b.planId).toBe(planId);
            expect(b.key).toBe(planId);
            submitted = true;
            tasks.push({
              id: "restore-job",
              state: "succeeded",
              stage: "complete",
              code: "RESTORE_STAGED",
              plan: { change: { kind: "restore.stage", vmId: uuid } },
            });
            return route.fulfill({ json: tasks[0] });
          }
          throw new Error("Unexpected restore request");
        }
        if (resource === "settings")
          return route.fulfill({
            json: {
              enabled: true,
              allowChanges: true,
              stateDirectory: "/mnt/fast/state",
              backupDirectory: "/mnt/bulk/backup",
              restoreDirectory: "/mnt/fast/restore",
              organization: {},
            },
          });
        if (resource === "tasks") return route.fulfill({ json: tasks });
        if (resource === "backups")
          return route.fulfill({
            json: {
              configured: true,
              directory: "/mnt/bulk/backup",
              observedAt: new Date().toISOString(),
              sets: [
                {
                  id: setId,
                  vmId: uuid,
                  vmName: "Recovery fixture",
                  status: "completed",
                  mode,
                  storedBytes: 1024,
                },
              ],
            },
          });
        return route.fallback();
      });
      await page.reload();
      await page
        .getByRole("navigation", { name: "Advanced VM navigation" })
        .getByRole("button", { name: "Backup center", exact: true })
        .click();
      if (mode === "live-disks")
        await expect(
          page.getByText(/Isolated recovery from a live backup requires/),
        ).toBeVisible();
      await expect(
        page.getByRole("button", { name: "Stage recovery files", exact: true }),
      ).toHaveCount(0);
      if (original) await openComponentSettings(page, "Restore with original UUID");
      await page
        .getByRole("button", {
          name: original
            ? "Review restore with original UUID"
            : "Review recovery file staging",
          exact: true,
        })
        .click();
      await expect(
        page.getByRole("status").filter({ hasText: "/mnt/fast/restore/" }),
      ).toContainText(
        original ? "switch the original VM" : "No VM is defined or started.",
      );
      await page
        .getByRole("button", { name: "Stage recovery files", exact: true })
        .click();
      await expect(
        page.getByRole("heading", {
          name: "Recovery file staging",
          exact: true,
        }),
      ).toBeVisible();
      expect(submitted).toBe(true);
    },
  );

for (const [original, missing] of [[false, false], [true, false], [true, true]])
  test(
    (missing ? "Replacement host" : original ? "Original" : "Isolated") +
      " recovery definition requires review and preserves staged identity",
    async ({ page }) => {
      const stageId = "a".repeat(32),
        planId = "b".repeat(32);
      let submitted = false;
      const tasks: any[] = [
        {
          id: "staged",
          state: "succeeded",
          code: "RESTORE_STAGED",
          stage: "complete",
          plan: {
            id: stageId,
            change: {
              kind: "restore.stage",
              vmId: uuid,
              mode: original ? "original-identity" : undefined,
            },
          },
        },
      ];
      await page.route("**/api.php*", async (route) => {
        const req = route.request(),
          resource = new URL(req.url()).searchParams.get("resource");
        if (req.method() === "POST") {
          const form = new URLSearchParams(req.postData() || "");
          expect(form.get("csrf_token")).toBe("fixture-token");
          const body = JSON.parse(form.get("payload") || "{}");
          if (body.action === "plan") {
            expect(body.change).toEqual({
              kind: "restore.define",
              mode: original ? "original-identity" : "isolated-validation",
              vmId: uuid,
              target: stageId,
              value: "",
              ...(missing ? {extra: "source-start-disabled"} : {}),
            });
            return route.fulfill({
              json: {
                id: planId,
                change: body.change,
                before: {
                  newVM: original
                    ? uuid
                    : "11111111-2222-4333-8444-555555555555",
                  priorState: missing ? "absent" : original ? "stopped" : undefined,
                },
                expires: new Date(Date.now() + 120000).toISOString(),
              },
            });
          }
          if (body.action === "submit") {
            expect(body.planId).toBe(planId);
            expect(body.key).toBe(planId);
            submitted = true;
            tasks.push({
              id: "defined",
              state: "succeeded",
              code: "RESTORE_DEFINED",
              stage: "complete",
              plan: {
                id: planId,
                change: { kind: "restore.define", vmId: uuid },
              },
            });
            return route.fulfill({ json: tasks[1] });
          }
          throw Error("Unexpected definition request");
        }
        if (resource === "vms")
          return route.fulfill({
            json: missing ? [] : [
              {
                uuid,
                name: "Recovery source",
                state: "shut off",
                saved: definition,
                capabilities: {},
              },
            ],
          });
        if (resource === "tasks") return route.fulfill({ json: tasks });
        if (resource === "settings")
          return route.fulfill({
            json: {
              enabled: true,
              allowChanges: true,
              stateDirectory: "/mnt/fast/state",
              organization: {},
            },
          });
        return route.fallback();
      });
      await page.reload();
      await page
        .getByRole("navigation", { name: "Advanced VM navigation" })
        .getByRole("button", { name: "Tasks", exact: true })
        .click();
      await expect(
        page.getByRole("button", {
          name: original
            ? "Restore original VM registration"
            : "Define stopped recovery VM",
          exact: true,
        }),
      ).toHaveCount(0);
      if (missing) {
        await expect(page.getByRole("button", {name: "Review defining recovery VM"})).toBeDisabled();
        await page.getByRole("checkbox", {name: /source VM cannot start/}).check();
      }
      await page
        .getByRole("button", {
          name: "Review defining recovery VM",
          exact: true,
        })
        .click();
      await expect(
        page.getByRole("status").filter({
          hasText: original ? uuid : "11111111-2222-4333-8444-555555555555",
        }),
      ).toContainText(
        missing ? "Register the missing VM" : original
          ? "Replace the existing stopped registration"
          : "autostart stays disabled",
      );
      await page
        .getByRole("button", {
          name: original
            ? "Restore original VM registration"
            : "Define stopped recovery VM",
          exact: true,
        })
        .click();
      await expect(
        page.getByRole("heading", { name: "Define recovery VM", exact: true }),
      ).toBeVisible();
      expect(submitted).toBe(true);
    },
  );

test("backup schedule edits preserve other settings and use explicit Apply", async ({
  page,
}) => {
  let writes = 0;
  let settings: any = {
    revision: "s1",
    version: 1,
    enabled: true,
    allowChanges: false,
    stateDirectory: "/mnt/fast/state",
    backupDirectory: "/mnt/bulk/backup",
    monitoring: false,
    sampleSeconds: 60,
    logging: false,
    history: false,
    organization: {},
    backupSchedules: [
      {
        vmId: uuid,
        enabled: false,
        time: "03:00",
        timezone: "Europe/Amsterdam",
        weekdays: [1, 2, 3, 4, 5],
      },
      {
        vmId: "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee",
        enabled: false,
        time: "04:00",
        timezone: "UTC",
        weekdays: [0],
      },
    ],
  };
  await page.route("**/api.php*", async (route) => {
    const req = route.request(),
      resource = new URL(req.url()).searchParams.get("resource");
    if (req.method() === "POST") {
      const form = new URLSearchParams(req.postData() || "");
      expect(form.get("csrf_token")).toBe("fixture-token");
      const body = JSON.parse(form.get("payload") || "{}");
      expect(body.action).toBe("settings.apply");
      expect(body.revision).toBe(settings.revision);
      expect(body.settings.allowChanges).toBe(false);
      expect(body.settings.monitoring).toBe(false);
      expect(body.settings.logging).toBe(false);
      expect(body.settings.backupSchedules[1]).toEqual(
        settings.backupSchedules[1],
      );
      expect(body.settings.backupSchedules[0]).toEqual({
        vmId: uuid,
        enabled: true,
        time: "02:30",
        timezone: "Europe/Amsterdam",
        weekdays: [1, 2, 3, 4, 5],
      });
      settings = { ...body.settings, revision: "s2" };
      writes++;
      return route.fulfill({ json: { changed: true } });
    }
    if (resource === "settings") return route.fulfill({ json: settings });
    if (resource === "schedules")
      return route.fulfill({
        json: {
          initialized: true,
          states: [{ vmId: uuid, next: "2026-11-16T01:30:00Z" }],
          runs: [
            {
              vmId: uuid,
              due: "2026-11-14T01:30:00Z",
              state: "skipped",
              reason: "VM must already be stopped",
            },
          ],
          paused: "Experimental VM changes are disabled.",
        },
      });
    return route.fallback();
  });
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("main")
    .getByRole("button", { name: "Automation", exact: true })
    .click();
  await expect(
    page.getByRole("heading", {
      name: "Scheduled backup",
      exact: true,
    }),
  ).toBeVisible();
  await page.getByLabel("Enable this backup schedule", { exact: true }).check();
  await page.getByLabel("Backup time", { exact: true }).fill("02:30");
  expect(writes).toBe(0);
  await expect(
    page.getByText(
      "Schedules are paused while the service or experimental VM changes are disabled.",
      { exact: true },
    ),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "Save backup schedule", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  expect(writes).toBe(1);
  await expect(
    page.getByText("VM must already be stopped", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("Next scheduled backup:", { exact: false }),
  ).toContainText("2026-11-16T01:30:00Z");
  await page.screenshot({
    path: test.info().outputPath("schedule-editor.png"),
    fullPage: true,
  });
});

test("empty backup weekdays are rejected without saving", async ({ page }) => {
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("main")
    .getByRole("button", { name: "Automation", exact: true })
    .click();
  for (const day of [
    "Sunday",
    "Monday",
    "Tuesday",
    "Wednesday",
    "Thursday",
    "Friday",
    "Saturday",
  ])
    await page.getByLabel(day, { exact: true }).uncheck();
  await page
    .getByRole("button", { name: "Save backup schedule", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText(
    "Select a time, timezone and at least one weekday.",
  );
});

test("retention is opt-in per VM, editable and reversible", async ({
  page,
}) => {
  const other = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee";
  let settings: any = {
    revision: "r1",
    version: 1,
    enabled: true,
    allowChanges: false,
    stateDirectory: "/mnt/fast/test",
    backupDirectory: "/mnt/bulk/test",
    organization: {},
    retainBackups: { [other]: 4 },
  };
  const writes: any[] = [];
  await page.route("**/api.php*", async (route) => {
    if (
      route.request().method() === "GET" &&
      new URL(route.request().url()).searchParams.get("resource") === "settings"
    )
      return route.fulfill({ json: settings });
    if (route.request().method() === "POST") {
      const payload = JSON.parse(
        new URLSearchParams(route.request().postData()!).get("payload")!,
      );
      expect(payload.action).toBe("settings.apply");
      expect(payload.revision).toBe(settings.revision);
      writes.push(payload.settings.retainBackups);
      settings = { ...payload.settings, revision: "r" + (writes.length + 1) };
      return route.fulfill({ json: { changed: true } });
    }
    return route.fallback();
  });
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("main")
    .getByRole("button", { name: "VM backups", exact: true })
    .click();
  await recoveryChoice(page, "Backup sets", "VM backup policy").click();
  const toggle = page.getByLabel("Automatically remove older backups"),
    keep = page.getByLabel("Successful backups to keep"),
    save = page.getByRole("button", { name: "Save retention policy" });
  await expect(toggle).not.toBeChecked();
  await expect(keep).toBeDisabled();
  await expect(keep).toHaveValue("7");
  await toggle.check();
  await keep.fill("101");
  await save.click();
  await expect(page.locator(".avm-message[role=status]")).toContainText(
    "Choose a number",
  );
  expect(writes).toEqual([]);
  await keep.fill("2");
  await save.click();
  await expect(page.locator(".avm-message[role=status]")).toContainText(
    "Settings saved",
  );
  expect(writes).toEqual([{ [other]: 4, [uuid]: 2 }]);
  await page.screenshot({
    path: test.info().outputPath("retention-settings.png"),
    fullPage: true,
  });
  await toggle.uncheck();
  await save.click();
  await expect(keep).toBeDisabled();
  expect(writes).toEqual([{ [other]: 4, [uuid]: 2 }, { [other]: 4 }]);
});
test("console link resolves the UUID and optical controls show live and saved media", async ({
  page,
}) => {
  const drive = { target: "sda", bus: "sata", supported: true };
  await page.route("**/api.php?resource=vms", (route) =>
    route.fulfill({
      json: [
        {
          uuid,
          name: "Media fixture",
          state: "running",
          active: {
            ...definition,
            consoleProtocol: "vnc",
            optical: [{ ...drive, source: "/mnt/fast/A.iso" }],
          },
          saved: {
            ...definition,
            optical: [{ ...drive, source: "/mnt/fast/B.iso" }],
          },
          capabilities: { "media.eject": { available: true, modes: ["both"] } },
        },
      ],
    }),
  );
  await page.reload();
  await page
    .getByRole("button", { name: "Media fixture", exact: true })
    .click();
  await page.getByText("Console",{exact:true}).click();
  const console = page.getByRole("link", { name: "VNC · New window" });
  await expect(console).toHaveAttribute(
    "href",
    "/plugins/unraid-advanced-vm/api.php?resource=console&vmId=" + uuid + "&view=browser",
  );
  await expect(console).toHaveAttribute("rel", "noopener noreferrer");
  await page.getByRole("button", { name: "Disks", exact: true }).click();
  await deviceChoice(page, "Storage", "sda").click();
  await expect(
    page.getByRole("cell", { name: "/mnt/fast/A.iso", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("cell", { name: "/mnt/fast/B.iso", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Eject ISO", exact: true }),
  ).toBeVisible();
});
for (const kind of [
  "backup.live",
  "snapshot.create",
  "snapshot.prune",
  "snapshot.restore",
]) {
  test(
    "review and submit " + kind + " for the selected VM",
    async ({ page }) => {
      let reviews = 0,
        submissions = 0;
      await page.route("**/api.php*", async (route) => {
        const req = route.request(),
          resource = new URL(req.url()).searchParams.get("resource");
        if (resource === "vms" && kind === "snapshot.restore") {
          return route.fulfill({
            json: [
              {
                uuid,
                name: "Home services",
                state: "shut off",
                saved: definition,
                capabilities: {},
              },
            ],
          });
        }
        if (resource === "settings")
          return route.fulfill({
            json: {
              version: 1,
              revision: "one",
              enabled: true,
              allowChanges: true,
              organization: {},
              backupDirectory: "/mnt/bulk/backups",
              stateDirectory: "/mnt/ssd/avm",
            },
          });
        if (resource === "snapshots")
          return route.fulfill({
            json: {
              vmId: uuid,
              complete: true,
              writable: true,
              ownedName: kind === "snapshot.prune" ? "RestorePoint" : "",
              managedNames: kind === "snapshot.restore" ? ["RestorePoint"] : [],
              entries:
                kind === "snapshot.prune" || kind === "snapshot.restore"
                  ? [
                      {
                        name: "RestorePoint",
                        source: "native",
                        description: "",
                        warnings: [],
                        files: [],
                        recognized: true,
                      },
                    ]
                  : [],
              warnings: [],
              observedAt: new Date().toISOString(),
            },
          });
        if (req.method() !== "POST") return route.fallback();
        const form = new URLSearchParams(req.postData()!);
        expect(form.get("csrf_token")).toBe("fixture-token");
        const payload = JSON.parse(form.get("payload")!);
        if (payload.action === "plan") {
          reviews++;
          expect(payload.change.kind).toBe(kind);
          expect(payload.change.vmId).toBe(uuid);
          if (kind === "backup.live")
            expect(payload.change.value).toBe(
              reviews === 1 ? "filesystem" : "crash",
            );
          if (kind.startsWith("snapshot."))
            expect(payload.change.target).toBe("RestorePoint");
          return route.fulfill({
            json: {
              id: "review-for-selected-vm",
              before: {
                disks: "2",
                safetyPoint: "BeforeRestore-1234567890ab",
                name: "RestorePoint",
                repository: "/mnt/data/backup",
                bytes: "1234567",
              },
              change: payload.change,
              expires: new Date(Date.now() + 60000).toISOString(),
            },
          });
        }
        expect(payload).toEqual({
          action: "submit",
          planId: "review-for-selected-vm",
          key: "review-for-selected-vm",
        });
        submissions++;
        return route.fulfill({ json: { id: "durable-task" } });
      });
      await openInventory(page);
      await page
        .getByRole("button", { name: "Home services", exact: true })
        .click();
      const live = kind === "backup.live",
        create = kind === "snapshot.create";
      await page
        .getByRole("main")
        .getByRole("button", {
          name: live ? "VM backups" : "Snapshots",
          exact: true,
        })
        .click();
      if (live)
        await recoveryChoice(page, "Backup sets", "Create backup").click();
      if (create)
        await recoveryChoice(
          page,
          "Snapshot timeline",
          "Create disk snapshot",
        ).click();
      if (create)
        await page
          .getByLabel("Snapshot name", { exact: true })
          .fill("RestorePoint");
      if (kind === "snapshot.prune") await openComponentSettings(page, "Remove disk snapshot");
      const review = page.getByRole("button", {
        name: live
          ? "Review live backup"
          : create
            ? "Review snapshot creation"
            : kind === "snapshot.restore"
              ? "Review snapshot restore"
              : "Review snapshot removal",
        exact: true,
      });
      const submit = page.locator(".avm-section-body").getByRole("button", {
        name: live
          ? "Start live backup"
          : create
            ? "Create disk snapshot"
            : kind === "snapshot.restore"
              ? "Restore selected snapshot"
              : "Merge and remove snapshot",
        exact: true,
      });
      await expect(submit).toHaveCount(0);
      await review.click();
      await expect(submit).toBeEnabled();
      if (kind === "snapshot.restore")
        await expect(
          page.getByText(
            /Pre-restore recovery point.*BeforeRestore-1234567890ab/,
          ),
        ).toBeVisible();
      if (live) {
        await page
          .getByLabel("Consistency", { exact: true })
          .selectOption("crash");
        await expect(submit).toHaveCount(0);
        await review.click();
      }
      expect(submissions).toBe(0);
      await submit.click();
      await expect.poll(() => submissions).toBe(1);
    },
  );
}

test("snapshot policy saves per VM and only the oldest managed point offers removal", async ({
  page,
}) => {
  const other = {
    vmId: "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee",
    capture: "snapshot",
    enabled: true,
    time: "04:30",
    timezone: "UTC",
    weekdays: [2],
    keep: 5,
  };
  const backup = {
    vmId: uuid,
    enabled: true,
    time: "03:00",
    timezone: "UTC",
    weekdays: [1],
  };
  let settings: any = {
    revision: "start",
    version: 1,
    enabled: true,
    allowChanges: true,
    stateDirectory: "/mnt/fast/state",
    backupDirectory: "/mnt/slow/backup",
    organization: {},
    monitoring: false,
    sampleSeconds: 60,
    logging: false,
    history: false,
    snapshotSchedules: [other],
    backupSchedules: [backup],
  };
  const writes: any[] = [];
  await page.route("**/api.php*", async (route) => {
    const req = route.request(),
      resource = new URL(req.url()).searchParams.get("resource");
    if (req.method() === "POST") {
      const form = new URLSearchParams(req.postData() || "");
      expect(form.get("csrf_token")).toBe("fixture-token");
      const body = JSON.parse(form.get("payload") || "{}");
      expect(body.action).toBe("settings.apply");
      expect(body.revision).toBe(settings.revision);
      expect(body.settings.snapshotSchedules[0]).toEqual(other);
      expect(body.settings.backupSchedules).toEqual([backup]);
      writes.push(body.settings);
      settings = { ...body.settings, revision: String(writes.length) };
      return route.fulfill({ json: { changed: true } });
    }
    if (resource === "settings") return route.fulfill({ json: settings });
    if (resource === "snapshots")
      return route.fulfill({
        json: {
          vmId: uuid,
          writable: true,
          complete: true,
          warnings: [],
          observedAt: "2026-11-15T08:00:00Z",
          ownedName: "First",
          managedNames: ["First", "Second"],
          entries: ["First", "Second", "Native"].map((name) => ({
            name,
            parent: name === "Second" ? "First" : "Base",
            description: "",
            source: "native",
            recognized: true,
            files: [],
            warnings: [],
            capture: "disk_only",
          })),
        },
      });
    return route.fallback();
  });
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("main")
    .getByRole("button", { name: "Snapshots", exact: true })
    .click();
  await recoveryChoice(
    page,
    "Snapshot timeline",
    "Create disk snapshot",
  ).click();
  await expect(
    page.getByRole("button", { name: "Review snapshot creation" }),
  ).toBeVisible();
  await recoveryChoice(page, "Snapshot timeline", /^First /).click();
  await openComponentSettings(page, "Remove disk snapshot");
  await expect(
    page
      .getByRole("article")
      .getByRole("button", { name: "Review snapshot removal" }),
  ).toBeEnabled();
  await recoveryChoice(page, "Snapshot timeline", /^Second /).click();
  await openComponentSettings(page, "Remove disk snapshot");
  await expect(
    page.getByText(
      "Only the oldest managed snapshot can be merged into its base.",
      { exact: true },
    ),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Review snapshot removal" }),
  ).toHaveCount(0);
  await recoveryChoice(
    page,
    "Snapshot timeline",
    "Snapshot schedule and retention",
  ).click();
  await page.addStyleTag({
    content: "button {white-space:nowrap; height:34px}",
  });
  const menu = page.getByRole("navigation", { name: "Snapshot timeline" });
  await expect(menu).toBeVisible();
  expect(
    await menu.evaluate((el) =>
      [el, ...el.querySelectorAll("button")].every(
        (n) =>
          n.scrollWidth <= n.clientWidth + 1 &&
          n.scrollHeight <= n.clientHeight + 1,
      ),
    ),
  ).toBe(true);
  const keep = page.getByLabel("Managed snapshots to keep");
  const timer = page.getByLabel("Enable this snapshot schedule");
  const save = page.getByRole("button", {
    name: "Save snapshot policy",
    exact: true,
  });
  await expect(keep).toHaveValue("3");
  await expect(timer).not.toBeChecked();
  for (const value of ["0", "63"]) {
    await keep.fill(value);
    await save.click();
    await expect(
      page.getByText("Choose a retention count between 1 and 62.", {
        exact: true,
      }),
    ).toBeVisible();
  }
  await keep.fill("2");
  await page.getByLabel("Snapshot time", { exact: true }).fill("05:45");
  await page.getByLabel("IANA timezone").fill("Europe/Amsterdam");
  await page.getByLabel("Sunday", { exact: true }).uncheck();
  await timer.check();
  expect(writes).toHaveLength(0);
  await save.click();
  await expect.poll(() => writes.length).toBe(1);
  expect(writes[0].snapshotSchedules[1]).toEqual({
    vmId: uuid,
    enabled: true,
    keep: 2,
    capture: "snapshot",
    time: "05:45",
    timezone: "Europe/Amsterdam",
    weekdays: [1, 2, 3, 4, 5, 6],
  });
  await expect(
    page.getByRole("button", { name: "Remove snapshot policy" }),
  ).toBeVisible();
  await timer.uncheck();
  await save.click();
  await expect.poll(() => writes.length).toBe(2);
  expect(writes[1].snapshotSchedules[1]).toMatchObject({
    keep: 2,
    enabled: false,
  });
  await expect(timer).not.toBeChecked();
  const policyURL = page.url();
  await expect(page).toHaveURL(url => url.hash === "#avm/vm/" + uuid + "/snapshots/policy");
  await page.getByRole("button", {name:"Open in backup scheduler", exact:true}).click();
  await expect(page.getByLabel("Virtual machine",{exact:true})).toHaveValue(uuid);
  await expect(keep).toHaveValue("2");
  await page.goBack(); await expect(page).toHaveURL(policyURL);
  await expect(page.getByRole("navigation",{name:"Snapshot timeline"}).getByRole("button",{name:"Snapshot schedule and retention"})).toHaveAttribute("aria-current","true");
  await expect(keep).toHaveValue("2");
  await page.reload(); await expect(keep).toHaveValue("2");
  await page.getByRole("button", { name: "Remove snapshot policy" }).click();
  await expect.poll(() => writes.length).toBe(3);
  expect(writes[2].snapshotSchedules).toEqual([other]);
});

test("native notifications require Apply and expose delivery status independently", async ({
  page,
}) => {
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Notifications" })
    .click();
  const toggle = page.getByLabel("Enable native task notifications");
  await expect(toggle).not.toBeChecked();
  await expect(
    page.getByText("No notification delivery recorded since startup."),
  ).toBeVisible();
  await toggle.check();
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  await page.reload();
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Notifications" })
    .click();
  await expect(toggle).toBeChecked();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Monitoring" })
    .click();
  await expect(page.getByLabel("Collect local statistics")).toBeChecked();
});
test("interrupted rollback offers only the revision-bound recovery action", async ({
  page,
}) => {
  const calls: string[] = [];
  await page.route("**/api.php*", async (route) => {
    const req = route.request(),
      resource = new URL(req.url()).searchParams.get("resource");
    if (resource === "tasks")
      return route.fulfill({
        json: [
          {
            id: "task1",
            state: "recovery_required",
            stage: "rollback_publish_point",
            plan: { change: { kind: "snapshot.restore", vmId: uuid } },
          },
        ],
      });
    if (resource === "settings") {
      return route.fulfill({
        json: { enabled: true, allowChanges: true, organization: {} },
      });
    }
    if (req.method() === "POST") {
      const body = JSON.parse(
        new URLSearchParams(req.postData() || "").get("payload") || "{}",
      );
      calls.push(body.action);
      if (body.action === "inspect")
        return route.fulfill({
          json: {
            outcomes: { definition: "restored_disk_mapping" },
            rollbackAction: "finish",
            canResolve: false,
            revision: "inspected-v1",
          },
        });
      expect(body).toEqual({
        action: "rollback.reconcile",
        jobId: "task1",
        revision: "inspected-v1",
      });
      return route.fulfill({ json: {} });
    }
    return route.fallback();
  });
  await page.reload();
  await page.getByRole("button", { name: "Tasks", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Acknowledge inspected outcome" }),
  ).toHaveCount(0);
  expect(calls).toEqual(["inspect"]);
  await page
    .getByRole("button", { name: "Finish verified snapshot registration" })
    .click();
  await expect.poll(() => calls).toEqual(["inspect", "rollback.reconcile"]);
});

test("template provisioning binds the reviewed name and submits only on confirmation", async ({
  page,
}) => {
  const source = "c".repeat(32),
    id = "a".repeat(32);
  const posts: string[] = [];
  await page.route("**/api.php*", async (route) => {
    const resource = new URL(route.request().url()).searchParams.get(
      "resource",
    );
    if (resource === "settings")
      return route.fulfill({
        json: {
          enabled: true,
          allowChanges: true,
          organization: {},
          monitoring: false,
          stateDirectory: "/mnt/test/state",
          backupDirectory: "/mnt/test/backups",
          instanceDirectory: "/mnt/test/instances",
          templateDirectory: "/mnt/test/templates",
        },
      });
    if (resource === "templates" || resource === "backups")
      return route.fulfill({
        json: {
          configured: true,
          directory:
            resource === "templates"
              ? "/mnt/test/templates"
              : "/mnt/test/backups",
          sets: [
            {
              id: source,
              vmId: uuid,
              vmName: "Base image",
              mode: resource === "templates" ? "template" : "stopped-full",
              status: "completed",
            },
          ],
        },
      });
    if (route.request().method() === "POST") {
      const body = JSON.parse(
        new URLSearchParams(route.request().postData()!).get("payload")!,
      );
      posts.push(body.action);
      expect(body.action === "plan" || body.action === "submit").toBeTruthy();
      if (body.action === "plan")
        return route.fulfill({
          json: {
            id,
            change: body.change,
            expires: new Date(Date.now() + 60000).toISOString(),
            before: {
              repository: "/mnt/test/templates",
              destination: "/mnt/test/instances",
              directory: "/mnt/test/instances/new",
              newVM: uuid,
              newName: body.change.value,
              bytes: "4096",
            },
          },
        });
      expect(body.planId).toBe(id);
      return route.fulfill({ json: { id } });
    }
    return route.fallback();
  });
  await page.reload();
  await page.getByRole("button", { name: "Templates", exact: true }).click();
  await page.getByRole("button", { name: /Base image Source backup/ }).click();
  await expect(
    page.getByRole("button", { name: "Review template creation" }),
  ).toBeDisabled();
  await expect(
    page.getByText("Confirm that the source guest was generalized."),
  ).toBeVisible();
  await page.getByRole("button", { name: /Base image Template/ }).click();
  await page.getByLabel("New VM name", { exact: true }).fill("First");
  await page
    .getByRole("button", { name: "Review template deployment" })
    .click();
  await expect(
    page.getByRole("button", { name: "Define new VM" }),
  ).toBeVisible();
  await page.getByLabel("New VM name", { exact: true }).fill("Second");
  await expect(page.getByRole("button", { name: "Define new VM" })).toHaveCount(
    0,
  );
  await page.getByLabel("Add a NoCloud seed for first boot").check();
  await expect(page.getByLabel("Ed25519 public SSH key")).toBeVisible();
  await page.getByLabel("Add a NoCloud seed for first boot").uncheck();
  await page
    .getByRole("button", { name: "Review template deployment" })
    .click();
  expect(posts).toEqual(["plan", "plan"]);
  await page.getByRole("button", { name: "Define new VM" }).click();
  await expect(page.getByRole("status")).toContainText("Task submitted");
  expect(posts).toEqual(["plan", "plan", "submit"]);
});

test("editing a startup rule invalidates its power action", async ({
  page,
}) => {
  await page.route("**/api.php?resource=settings", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        allowChanges: true,
        organization: {},
        stateDirectory: "/mnt/test/state",
        startupRules: { [uuid]: { after: [], ready: "running", timeout: 30 } },
      },
    }),
  );
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("main")
    .getByRole("button", { name: "Automation", exact: true })
    .click();
  await page
    .getByRole("navigation", { name: "Automation items" })
    .getByRole("button", { name: /^Startup dependencies/ })
    .click();
  await expect(
    page.getByRole("button", { name: "Review dependency startup" }),
  ).toBeVisible();
  const readiness = page.getByLabel("Readiness check", { exact: true });
  for (const [mode, explanation] of [
    ["running", "The hypervisor reports that the VM is running."],
    ["agent", "The guest agent responds inside the operating system."],
    ["http", "The guest URL returns HTTP 2xx. Use a health endpoint that checks the application and its dependencies."],
    ["tcp", "The guest accepts a connection on the selected port."],
  ]) {
    await readiness.selectOption(mode);
    await expect(page.getByText(explanation, {exact:true})).toBeVisible();
  }
  await expect(page.getByLabel("Guest address")).toBeEnabled();
  await expect(
    page.getByRole("button", { name: "Review dependency startup" }),
  ).toHaveCount(0);
  await expect(
    page.getByText(
      "Save the edited startup policy before reviewing the order.",
    ),
  ).toBeVisible();
});

test("an unavailable backup pool leaves deployment from a published template available", async ({
  page,
}) => {
  await page.route("**/api.php?resource=settings", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        allowChanges: true,
        stateDirectory: "/mnt/test/state",
        organization: {},
        templateDirectory: "/mnt/t/library",
        instanceDirectory: "/mnt/t/instances",
      },
    }),
  );
  await page.route("**/api.php?resource=backups", (route) =>
    route.fulfill({ status: 409, json: { error: "Backup pool offline" } }),
  );
  await page.route("**/api.php?resource=templates", (route) =>
    route.fulfill({
      json: {
        configured: true,
        directory: "/mnt/t/library",
        sets: [
          {
            id: "a".repeat(32),
            vmId: uuid,
            vmName: "Immutable source",
            mode: "template",
            status: "completed",
          },
        ],
      },
    }),
  );
  await page.reload();
  await page.getByRole("button", { name: "Templates", exact: true }).click();
  await page.getByLabel("New VM name", { exact: true }).fill("Fresh");
  await expect(page.getByText(/Backup pool offline/).first()).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Review template deployment" }),
  ).toBeEnabled();
});

test("transfer review binds the source, hardware and destination before submission", async ({
  page,
}) => {
  const directory = "/mnt/test/transfer",
    dst = "/mnt/test/instances";
  await page.route("**/api.php?resource=settings", (r) =>
    r.fulfill({
      json: {
        enabled: true,
        allowChanges: true,
        stateDirectory: "/mnt/test/state",
        organization: {},
        transferDirectory: directory,
        instanceDirectory: dst,
      },
    }),
  );
  await page.route("**/api.php?resource=transfers", (r) =>
    r.fulfill({
      json: {
        directory,
        entries: [
          { name: "debian.raw", format: "raw", label: "debian.raw" },
          { name: "appliance.ovf", format: "ovf", label: "appliance.ovf" },
        ],
      },
    }),
  );
  const submitted: string[] = [];
  await page.route("**/api.php", async (r) => {
    const body = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload")!,
    );
    submitted.push(body.action);
    if (body.action === "submit")
      return r.fulfill({ json: { id: "import-job" } });
    const change = body.change;
    return r.fulfill({
      json: {
        id: "a".repeat(32),
        expires: new Date(Date.now() + 90000).toISOString(),
        change,
        before: {
          newName: change.value,
          newVM: uuid,
          directory: dst + "/import-a",
          destination: dst,
          repository: directory,
          bytes: "8000000",
          hardware: "2 vCPU",
          notes: "Omitted optional hardware resource 35",
        },
      },
    });
  });
  await page.reload();
  await page
    .getByRole("button", { name: "Import / Export", exact: true })
    .click();
  await page.getByRole("button", { name: /Source VM.*shut off/ }).click();
  await page.getByRole("button", { name: "Review export" }).click();
  await expect(
    page.getByRole("button", { name: "Export VM", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: /debian.raw RAW/ }).click();
  await expect(
    page.getByRole("button", { name: "Export VM", exact: true }),
  ).toHaveCount(0);
  await page.getByLabel("New VM name", { exact: true }).fill("Imported");
  await page.getByRole("button", { name: "Review import" }).click();
  await expect(
    page.getByRole("button", { name: "Import VM", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: /appliance.ovf OVF/ }).click();
  await page.getByLabel("New VM name", { exact: true }).fill("Appliance");
  await expect(
    page.getByRole("button", { name: "Import VM", exact: true }),
  ).toHaveCount(0);
  await expect(page.getByLabel("Memory (MiB)", { exact: true })).toBeHidden();
  await page.getByRole("button", { name: "Review import" }).click();
  await expect(
    page.getByText(/Omitted optional hardware resource 35/),
  ).toBeVisible();
  await page.getByRole("button", { name: "Import VM", exact: true }).click();
  expect(submitted).toEqual(["plan", "plan", "plan", "submit"]);
});

test("per-VM preparation and disk relocation review follow the selected VM", async ({
  page,
}) => {
  const h = {
    agent: true,
    platform: true,
    limitKiB: 0,
    slots: 0,
    used: 0,
    cpuReason: "Reserve more maximum vCPUs while the VM is stopped.",
    memoryReason:
      "Reserve a memory ceiling, DIMM slots and one NUMA node while the VM is stopped.",
  };
  const d = {
    ...definition,
    maxVcpus: 4,
    hotplug: h,
    disks: definition.disks.map((d) => ({ ...d, chainKnown: true })),
  };
  const caps = {
    "cpu.hotplug": { available: false, reason: h.cpuReason },
    "memory.hotplug": { available: false, reason: h.memoryReason },
  };
  const vm = { ...hardwareVMs[0], active: d, saved: d, capabilities: caps };
  await page.route("**/api.php?resource=vms", (r) => r.fulfill({ json: [vm] }));
  await page.route("**/api.php?*resource=guest-capacity", route => {
    expect(new URL(route.request().url()).searchParams.get("vmId")).toBe(vm.uuid);
    return route.fulfill({json:{cpu:"4 CPUs online",memory:"4096 MiB online"}});
  });
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page.getByRole("button", { name: "Hardware", exact: true }).click();
  await openComponentSettings(page, "CPU hotplug");
  await expect(page.getByText(h.cpuReason, { exact: true })).toBeVisible();
  await page
    .getByRole("navigation", { name: "Hardware sections" })
    .getByRole("button", { name: /^Memory/ })
    .click();
  await openComponentSettings(page, "Memory hotplug");
  await expect(page.getByText(h.memoryReason, { exact: true })).toBeVisible();
  await expect(page.getByText("4 CPUs online · 4096 MiB online")).toBeVisible();
  await page.getByRole("button", { name: "Disks", exact: true }).click();
  await openComponentSettings(page, "Live disk relocation");
  await expect(deviceChoice(page, "Storage", "vda")).toHaveAttribute(
    "aria-current",
    "true",
  );
  await expect(
    page.getByRole("button", { name: "Review live relocation" }),
  ).toBeDisabled();
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page.getByLabel("Enable experimental VM changes").check();
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page.getByRole("button", { name: "Disks", exact: true }).click();
  await openComponentSettings(page, "Live disk relocation");
  let reviews = 0;
  await page.route("**/api.php", async (r) => {
    const body = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload") || "{}",
    );
    expect(body.action).toBe("plan");
    expect(body.change.kind).toBe("disk.relocate");
    expect(body.change.vmId).toBe(uuid);
    reviews++;
    return r.fulfill({
      json: {
        id: "review",
        expires: new Date(Date.now() + 60000).toISOString(),
        change: body.change,
        before: {
          source: d.disks[0].source,
          destination: body.change.value + "/move-abc/vda.raw",
          bytes: "4096",
        },
      },
    });
  });
  await page
    .getByLabel("Destination directory on a pool", {exact:true})
    .fill("/mnt/ssd/moves");
  await page.getByRole("button", { name: "Review live relocation" }).click();
  await expect(
    page.getByRole("button", { name: "Move reviewed disk" }),
  ).toBeVisible();
  await page
    .getByLabel("Destination directory on a pool", {exact:true})
    .fill("/mnt/other/moves");
  await expect(
    page.getByRole("button", { name: "Move reviewed disk" }),
  ).toHaveCount(0);
  expect(reviews).toBe(1);
});

test("host overview isolates peer failures and reads only when opened or refreshed", async ({
  page,
}) => {
  let reads = 0;
  await page.route("**/api.php?resource=hosts", (r) => {
    reads++;
    const snap = {
      hostId: "a".repeat(64),
      name: "Alpha",
      os: "7.3.4",
      plugin: "test",
      at: new Date().toISOString(),
      vms: [
        {
          uuid,
          name: "Shared VM name",
          state: "running",
          vcpus: 2,
          memoryKiB: 2048,
        },
      ],
    };
    return r.fulfill({
      json: [
        { label: "Local host", status: "online", inventory: snap },
        {
          label: "Lab",
          endpoint: "lab:22",
          status: "online",
          inventory: { ...snap, name: "Beta", hostId: "b".repeat(64) },
        },
        { label: "Offline", endpoint: "offline:22", status: "unreachable" },
      ],
    });
  });
  await page.getByRole("button", { name: "Hosts", exact: true }).click();
  await expect(page.getByRole("cell", { name: "Shared VM name" })).toHaveCount(
    2,
  );
  await expect(
    page.getByText("Host is unreachable.", { exact: true }),
  ).toBeVisible();
  expect(reads).toBe(1);
  await page.getByRole("button", {name:"Virtual machines",exact:true}).click();
  await page.getByRole("button", {name:"Hosts",exact:true}).click();
  await expect.poll(() => reads).toBe(2);
});
test("host connection settings use explicit Apply and a separate pairing action", async ({
  page,
}) => {
  let creates = 0;
  await page.route("**/api.php?resource=host-pairing", (r) =>
    r.fulfill({ json: { hostKey: "ssh-ed25519 test" } }),
  );
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Hosts & Connections" })
    .click();
  await expect(
    page.getByRole("button", { name: "Create inventory pairing key" }),
  ).toBeDisabled();
  await page.getByRole("button", { name: "Add remote host" }).click();
  await page.getByLabel("Host label", { exact: true }).fill("Lab");
  await page.getByLabel("Hostname or IP address").fill("lab.example");
  await page
    .getByLabel("Pinned Ed25519 host public key")
    .fill("ssh-ed25519 fixture");
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Storage" })
    .click();
  await page
    .getByLabel("State directory", { exact: true })
    .fill("/mnt/test/state");
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await expect(
    page.getByRole("status").filter({ hasText: "Settings saved" }),
  ).toBeVisible();
  await page.reload();
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Hosts & Connections" })
    .click();
  await expect(page.getByLabel("Host label", { exact: true })).toHaveValue(
    "Lab",
  );
  await page.route("**/api.php", (r) => {
    const body = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload") || "{}",
    );
    expect(body.action).toBe("hosts.identity");
    creates++;
    return r.fulfill({ json: { authorizedKey: "restricted-public-line" } });
  });
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Hosts & Connections" })
    .click();
  expect(creates).toBe(0);
  await page
    .getByRole("button", { name: "Create inventory pairing key" })
    .click();
  await expect(page.getByText("restricted-public-line")).toBeVisible();
  expect(creates).toBe(1);
});

test("offline move review expires when the destination mapping changes", async ({
  page,
}) => {
  await page.route("**/api.php?resource=settings", (r) =>
    r.fulfill({
      json: {
        enabled: true,
        allowChanges: true,
        stateDirectory: "/mnt/test/state",
        organization: {},
        transferDirectory: "/mnt/test/export",
        hosts: [{ label: "Other host" }],
      },
    }),
  );
  let submits = 0;
  await page.route("**/api.php", (r) => {
    const body = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload")!,
    );
    if (body.action === "submit") {
      submits++;
      return r.fulfill({ json: { id: body.planId } });
    }
    expect(body.change.kind).toBe("vm.relocate");
    expect(body.change.mode).toBe("offline");
    expect(body.change.target).toBe("Other host");
    return r.fulfill({
      json: {
        id: "a".repeat(32),
        expires: new Date(Date.now() + 90000).toISOString(),
        change: body.change,
        before: {
          name: "<img src=x onerror=alert(1)>",
          destinationHost: "b".repeat(64),
          destinationDirectory: "/mnt/dest/moved",
          bytes: "1048576",
          sourceAutostart: "true",
        },
      },
    });
  });
  await page.reload();
  await page
    .getByRole("button", { name: "Import / Export", exact: true })
    .click();
  await page.getByRole("button", { name: /Source VM.*shut off/ }).click();
  await page.getByRole("button", { name: "Review offline move" }).click();
  await expect(
    page.getByRole("button", { name: "Move VM", exact: true }),
  ).toBeVisible();
  await page.getByLabel("Destination bridge override").fill("br1");
  await expect(
    page.getByRole("button", { name: "Move VM", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "Review offline move" }).click();
  await page.getByRole("button", { name: "Move VM", exact: true }).click();
  expect(submits).toBe(1);
});

test("downtime consent belongs to one VM and requires explicit Apply", async ({
  page,
}) => {
  const other = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee";
  let settings: any = {
    revision: "first",
    enabled: true,
    allowChanges: true,
    backupDirectory: "/mnt/bulk/backup",
    stateDirectory: "/mnt/fast/state",
    organization: {},
    backupShutdownSeconds: { [other]: 45 },
  };
  let writes = 0;
  await page.route("**/api.php*", async (route) => {
    const request = route.request();
    if (request.method() === "POST") {
      const form = new URLSearchParams(request.postData() || "");
      expect(form.get("csrf_token")).toBe("fixture-token");
      const body = JSON.parse(form.get("payload") || "{}");
      expect(body.action).toBe("settings.apply");
      expect(body.revision).toBe(settings.revision);
      expect(body.settings.backupShutdownSeconds[other]).toBe(45);
      settings = { ...body.settings, revision: String(++writes) };
      return route.fulfill({ json: { changed: true } });
    }
    if (new URL(request.url()).searchParams.get("resource") === "settings")
      return route.fulfill({ json: settings });
    return route.fallback();
  });
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("main")
    .getByRole("button", { name: "VM backups", exact: true })
    .click();
  await recoveryChoice(page, "Backup sets", "VM backup policy").click();
  const consent = page.getByLabel(
    "Allow this VM to shut down for full backups",
    { exact: true },
  );
  const review = page.getByRole("button", {
    name: "Review backup with shutdown",
  });
  await expect(consent).not.toBeChecked();
  await expect(review).toHaveCount(0);
  await consent.check();
  await page.getByLabel("Graceful shutdown timeout in seconds").fill("90");
  expect(writes).toBe(0);
  await page.getByRole("button", { name: "Save downtime policy" }).click();
  await recoveryChoice(page, "Backup sets", "Create backup").click();
  await expect(review).toBeEnabled();
  expect(settings.backupShutdownSeconds[uuid]).toBe(90);
  await recoveryChoice(page, "Backup sets", "VM backup policy").click();
  await consent.uncheck();
  await page.getByRole("button", { name: "Save downtime policy" }).click();
  await recoveryChoice(page, "Backup sets", "Create backup").click();
  await expect(review).toHaveCount(0);
  expect(settings.backupShutdownSeconds).toEqual({ [other]: 45 });
  expect(writes).toBe(2);
});

test("disk selection shows named blockers without review and rejects late or unverified results", async ({
  page,
}) => {
  const disks = ["hdc", "hdd", "hde"].map((target) => ({
    ...definition.disks[0],
    target,
    offlineGrow: true,
  }));
  const vm = {
    uuid,
    name: "Selection fixture",
    state: "shut off",
    revision: "selected",
    saved: { ...definition, disks },
    capabilities: { "disk.grow": { available: true, modes: ["offline"] } },
  };
  await page.route("**/api.php?resource=vms", (r) => r.fulfill({ json: [vm] }));
  let requests = 0;
  await enableChanges(page);
  await page.route("**/api.php", (r) => {
    requests++;
    return r.fulfill({ status: 409, json: { error: "unexpected mutation" } });
  });
  let release!: () => void;
  const delayed = new Promise<void>((resolve) => {
    release = resolve;
  });
  let fail = true;
  await page.route("**/api.php?*resource=disk-growth*", async (r) => {
    const target = new URL(r.request().url()).searchParams.get("target");
    if (target === "hde" && fail) {
      fail = false;
      return r.fulfill({ status: 503, json: { error: "Unavailable" } });
    }
    if (target === "hdd") await delayed;
    return r.fulfill({
      json: {
        vmId: uuid,
        revision: "selected",
        target,
        available: target !== "hdc",
        capacity: "8589934592",
        snapshots: target === "hdc" ? ["recover to begin", "<img src=x>"] : [],
      },
    });
  });
  await page.getByRole("button", { name: "Virtual machines", exact: true }).click();
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await page
    .getByRole("button", { name: "Selection fixture", exact: true })
    .click();
  await page.getByRole("button", { name: "Disks", exact: true }).click();
  const notice = page
    .getByRole("region", { name: "Grow disk", exact: true })
    .locator(".avm-guidance");
  const review = page.getByRole("button", {
    name: "Review change",
    exact: true,
  });
  await expect(
    notice.getByText("recover to begin", { exact: true }),
  ).toBeVisible();
  await expect(notice.locator("img")).toHaveCount(0);
  await expect(review).toBeDisabled();
  await deviceChoice(page, "Storage", "hdd").click();
  await expect(notice).toContainText("Checking disk");
  await deviceChoice(page, "Storage", "hdc").click();
  await expect(notice).toContainText("recover to begin");
  release();
  await expect(review).toBeDisabled();
  await deviceChoice(page, "Storage", "hde").click();
  await expect(notice).toContainText("Disk eligibility could not be verified");
  await expect(review).toBeDisabled();
  await notice.getByRole("button", { name: "Check again" }).click();
  await expect(review).toBeEnabled();
  await expect(notice).not.toContainText("recover to begin");
  expect(requests).toBe(0);
});

test("hardware sections use the native width and show help where the user edits", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1920, height: 1080 });
  await enableChanges(page);
  await tuningVM(page);
  await page.getByRole("button", { name: "Hardware", exact: true }).click();
  await openComponentSettings(page, "Change configuration");
  const sections = page.getByRole("navigation", { name: "Hardware sections" });
  await expect(
    sections.getByRole("button", { name: /Processor/ }),
  ).toHaveAttribute("aria-current", "true");
  await expect(page.locator("#avm-root")).toHaveJSProperty(
    "clientWidth",
    await page
      .locator("#avm-root")
      .evaluate((e) => e.parentElement!.clientWidth),
  );
  await page.setViewportSize({ width: 1270, height: 720 });
  await page.addStyleTag({
    content: "html {font-size:10px} td, th {white-space:nowrap}",
  });
  expect(
    await page
      .locator(".avm-hardware .avm-card")
      .evaluateAll((cards) =>
        cards.every((card) => card.scrollWidth <= card.clientWidth + 1),
      ),
  ).toBe(true);
  await page.addStyleTag({
    content: "select {height:34px; appearance:none}",
  });
  const mode = page.getByLabel("Apply mode", { exact: true }).first();
  const metrics = await mode.evaluate((control) => {
    const css = getComputedStyle(control);
    return {
      arrow: css.appearance,
      contentHeight:
        control.clientHeight -
        parseFloat(css.paddingTop) -
        parseFloat(css.paddingBottom),
      requiredHeight: 1.5 * parseFloat(css.fontSize),
    };
  });
  expect(metrics.arrow).toBe("auto");
  expect(metrics.contentHeight + 1).toBeGreaterThanOrEqual(
    metrics.requiredHeight,
  );
  const cpu = page.getByLabel("Host CPU set", { exact: true });
  await cpu.focus();
  await expect(
    page.getByText(
      "Enter online host CPU numbers, for example 0-3,6. The selected thread will run on those CPUs.",
      { exact: true },
    ),
  ).toBeVisible();
  await sections.getByRole("button", { name: /^Memory/ }).click();
  await openComponentSettings(page, "Memory hotplug");
  await expect(cpu).toHaveCount(0);
  await expect(
    page.getByRole("heading", { name: "Memory hotplug" }),
  ).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
});

test("adapter settings and reviews stay with the selected MAC and its scope", async ({
  page,
}) => {
  await enableChanges(page);
  await networkVM(page);
  const original = "02:11:22:33:44:55",
    direct = "02:11:22:33:44:56",
    saved = "02:11:22:33:44:57";
  const bw = page.getByRole("region", {
    name: "Network bandwidth",
    exact: true,
  });
  const link = page.getByRole("region", { name: "Network link", exact: true });
  await page.route("**/api.php?resource=vms", async (route) => {
    const adapter = {
      ...definition.nics[0],
      mac: original,
      type: "bridge",
      detachable: true,
    };
    const liveOnly = {
      ...adapter,
      mac: direct,
      type: "direct",
      bridge: "",
      hostDevice: "eth3",
      detachable: false,
      detachReason:
        "Only non-boot bridge VirtIO adapters on supported PCI slots can be removed",
    };
    const stored = { ...adapter, mac: saved };
    const caps = Object.fromEntries(
      ["nic.link", "nic.bandwidth", "nic.detach"].map((k) => [
        k,
        { available: true, modes: ["live", "both", "config"] },
      ]),
    );
    return route.fulfill({
      json: [
        {
          uuid,
          name: "Network scope fixture",
          revision: "net",
          state: "running",
          saved: { ...definition, nics: [adapter, stored] },
          active: { ...definition, nics: [adapter, liveOnly] },
          capabilities: caps,
        },
      ],
    });
  });
  await openInventory(page);
  await page
    .getByRole("button", { name: "Network scope fixture", exact: true })
    .click();
  await page.getByRole("button", { name: "Network", exact: true }).click();
  let plans = 0,
    submits = 0;
  await page.route("**/api.php", async (route) => {
    const body = JSON.parse(
      new URLSearchParams(route.request().postData() || "").get("payload") ||
        "{}",
    );
    if (body.action === "submit") submits++;
    expect(body.action).toBe("plan");
    expect(body.change).toMatchObject({
      target: saved,
      mode: "config",
      kind: "nic.link",
      value: "down",
    });
    plans++;
    return route.fulfill({
      json: {
        id: "saved-link",
        change: body.change,
        beforeScopes: { config: { value: "up" } },
        expires: new Date(Date.now() + 60000).toISOString(),
      },
    });
  });
  const nav = deviceMenu(page, "Network");
  await deviceChoice(page, "Network", direct).focus();
  await page.keyboard.press("Enter");
  await openComponentSettings(page, "Network bandwidth");
  await expect(deviceChoice(page, "Network", direct)).toHaveAttribute(
    "aria-current",
    "true",
  );
  await expect(
    bw.getByText(
      "Traffic limits require a bridge interface. Select a bridged adapter.",
    ),
  ).toBeVisible();
  await expect(
    bw.getByRole("button", { name: "Review change" }),
  ).toBeDisabled();
  await expect(nav.getByRole("button", { name: /Active only/ })).toBeVisible();
  await page
    .getByText("Active and saved configuration", { exact: true })
    .click();
  await expect(
    page.getByRole("row", { name: /Host interface eth3 Absent/ }),
  ).toBeVisible();
  await deviceChoice(page, "Network", saved).click();
  await openComponentSettings(page, "Network link", "Network bandwidth");
  await expect(link.getByLabel("Apply mode")).toHaveValue("config");
  await expect(bw.getByRole("button", { name: "Review change" })).toBeEnabled();
  expect(plans).toBe(0);
  await link.getByLabel("Link state", { exact: true }).selectOption("down");
  await link.getByRole("button", { name: "Review change" }).click();
  await expect(
    link.getByRole("button", { name: "Apply reviewed change" }),
  ).toBeVisible();
  await deviceChoice(page, "Network", original).click();
  await expect(
    page.getByRole("button", { name: "Apply reviewed change" }),
  ).toHaveCount(0);
  expect(plans).toBe(1);
  expect(submits).toBe(0);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
});
test("empty device lists keep separate disk and adapter attachment workflows", async ({
  page,
}) => {
  await page.route("**/api.php?resource=vms", (r) =>
    r.fulfill({
      json: [
        {
          uuid,
          name: "Empty VM",
          state: "shut off",
          revision: "empty",
          saved: { ...definition, disks: [], nics: [] },
          capabilities: {},
        },
      ],
    }),
  );
  await page.reload();
  await page.getByRole("button", { name: "Empty VM", exact: true }).click();
  for (const [area, entry, reason] of [
    [
      "Storage",
      "Attach virtual disk",
      "No virtual disks or optical drives in this VM.",
    ],
    ["Network", "Add network adapter", "No network adapters in this VM."],
  ] as const) {
    await page.getByRole("button", { name: area === "Storage" ? "Disks" : area, exact: true }).click();
    await expect(deviceMenu(page, area).getByRole("button")).toHaveCount(area==="Storage"?4:1);
    await expect(deviceChoice(page, area, entry)).toHaveAttribute(
      "aria-current",
      "true",
    );
    await expect(page.getByText(reason, { exact: true })).toBeVisible();
  }
});

test("switching backup sets keeps restore and cleanup guidance with the chosen set and discards pending reviews", async ({
  page,
}) => {
  const first = "a".repeat(32),
    second = "b".repeat(32);
  let release!: () => void;
  const delayed = new Promise<void>((done) => (release = done));
  const posts: string[] = [];
  let snapshotReads = 0;
  await page.route("**/api.php*", async (route) => {
    const req = route.request(),
      resource = new URL(req.url()).searchParams.get("resource");
    if (resource === "settings")
      return route.fulfill({
        json: {
          enabled: true,
          allowChanges: true,
          stateDirectory: "/mnt/a/state",
          restoreDirectory: "/mnt/a/restore",
          backupDirectory: "/mnt/b/backup",
          organization: {},
        },
      });
    if (resource === "backups")
      return route.fulfill({
        json: {
          configured: true,
          vmId: uuid,
          directory: "/mnt/b/backup",
          sets: [
            {
              id: first,
              vmId: uuid,
              vmName: "Home services",
              created: "2026-11-15T09:00:00Z",
              status: "completed",
              mode: "stopped-full",
              cleanup: "restore_hold",
              diskTargets: ["hdc"],
              recoveryRoles: ["config", "firmware", "tpm"],
              storedBytes: 5,
            },
            {
              id: second,
              vmId: uuid,
              vmName: "Home services",
              created: "2026-11-14T09:00:00Z",
              status: "completed",
              mode: "live-disks",
              cleanup: "over_limit",
              keep: 1,
              storedBytes: 4,
            },
          ],
        },
      });
    if (resource === "snapshots") {
      snapshotReads++;
      return route.fulfill({
        json: {
          vmId: uuid,
          complete: true,
          entries: [{ name: "Native recovery point" }],
        },
      });
    }
    if (req.method() === "POST") {
      const body = JSON.parse(
        new URLSearchParams(req.postData()!).get("payload")!,
      );
      posts.push(body.action);
      expect(body.action).toBe("plan");
      expect(body.change).toMatchObject({
        vmId: uuid,
        target: first,
        mode: "original-identity",
      });
      await delayed;
      return route.fulfill({
        json: {
          change: body.change,
          id: "review-A",
          expires: new Date(Date.now() + 60000).toISOString(),
          before: { directory: "/mnt/a/restore/A", newVM: uuid },
        },
      });
    }
    return route.fallback();
  });
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("navigation", { name: "VM sections" })
    .getByRole("button", { name: "VM backups" })
    .click();
  await openComponentSettings(page, "Restore with original UUID", "Automatic cleanup");
  const tab = page.getByRole("article");
  await expect(
    tab.getByText(/Registration is blocked by existing snapshots/),
  ).toContainText("Native recovery point");
  await expect(tab.getByText(/A restore uses this backup/)).toBeVisible();
  await tab
    .getByText("Backup contents and verification", { exact: true })
    .click();
  await expect(tab.locator("dd").getByText("hdc", { exact: true })).toBeVisible();
  await expect(tab.getByText(/Software TPM/)).toBeVisible();
  await tab
    .getByRole("button", { name: "Review restore with original UUID" })
    .click();
  await expect.poll(() => posts.length).toBe(1);
  await recoveryChoice(page, "Backup sets", /bbbbbbbb/).click();
  await openComponentSettings(page, "Restore with original UUID", "Automatic cleanup");
  release();
  await expect(
    tab.getByText(/This backup is outside the keep count/),
  ).toBeVisible();
  await expect(
    tab.getByText(/Original UUID recovery requires a stopped full backup/),
  ).toBeVisible();
  await expect(
    tab.getByRole("button", { name: "Stage recovery files" }),
  ).toHaveCount(0);
  await expect(tab.getByText(/Native recovery point/)).toHaveCount(0);
  await recoveryChoice(page, "Backup sets", /aaaaaaaa/).click();
  await openComponentSettings(page, "Restore with original UUID");
  await expect(tab.getByText(/Native recovery point/)).toBeVisible();
  await expect(
    tab.getByRole("button", { name: "Stage recovery files" }),
  ).toHaveCount(0);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
  expect(snapshotReads).toBe(1);
  expect(posts).toEqual(["plan"]);
});

test("automation scopes schedule runs, prerequisites and task links to the selected item", async ({
  page,
}) => {
  const parent = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee",
    job = "b1".repeat(16);
  let lookups = 0;
  const requests: string[] = [];
  const schedule = {
    vmId: uuid,
    enabled: true,
    timezone: "UTC",
    time: "04:00",
    weekdays: [1],
  };
  const state = {
    enabled: true,
    allowChanges: true,
    stateDirectory: "/mnt/ssd/state",
    backupDirectory: "/mnt/data/backups",
    organization: {},
    backupSchedules: [schedule],
    snapshotSchedules: [{ ...schedule, capture: "snapshot", keep: 3 }],
    startupRules: {
      [uuid]: { ready: "running", after: [parent], timeout: 60 },
      [parent]: {
        ready: "tcp",
        address: "192.0.2.10:443",
        after: [],
        timeout: 36,
      },
    },
  };
  await page.route("**/api.php*", async (r) => {
    if (r.request().method() === "POST") {
      requests.push(r.request().postData()!);
      return r.fulfill({ status: 409, json: { error: "Unexpected mutation" } });
    }
    const q = new URL(r.request().url()).searchParams.get("resource");
    if (q === "settings") return r.fulfill({ json: state });
    if (q === "vms")
      return r.fulfill({
        json: [
          {
            uuid,
            name: "Selected VM",
            state: "shut off",
            nativeAutostart: false,
            saved: definition,
            capabilities: {},
          },
          {
            uuid: parent,
            name: "Database VM",
            state: "running",
            nativeAutostart: true,
            saved: definition,
            capabilities: {},
          },
        ],
      });
    if (q === "schedules")
      return r.fulfill({
        json: {
          initialized: true,
          states: [
            { vmId: uuid, next: "2026-11-23T03:00:00Z" },
            { vmId: uuid, kind: "snapshot", next: "2026-11-23T04:00:00Z" },
          ],
          runs: [
            {
              vmId: uuid,
              key: "schedule:" + uuid + ":day",
              state: "skipped",
              reason: "Backup pool offline",
              due: "previous",
            },
            {
              vmId: uuid,
              key: "schedule:snapshot:" + uuid + ":day",
              state: "submitted",
              reason: "Selected snapshot run",
              due: "previous",
              jobId: job,
            },
            {
              vmId: parent,
              key: "schedule:snapshot:" + parent + ":day",
              state: "skipped",
              reason: "Foreign run",
              due: "previous",
            },
          ],
        },
      });
    if (q === "tasks")
      return r.fulfill({json:[{id:"foreign",stage:"complete",state:"succeeded",
        plan:{change:{vmId:parent,kind:"disk.grow"}}}]});
    if (q === "task-history") {
      const params = new URL(r.request().url()).searchParams;
      expect(params.get("taskId")).toBe(job);
      expect(params.get("vmId")).toBe(uuid);
      lookups++;
      return r.fulfill({json:{jobs:[{id:job,stage:"complete",state:"succeeded",
        plan:{change:{vmId:uuid,kind:"snapshot.create"}}}]}});
    }
    return r.fallback();
  });
  await page.reload();
  await page.getByRole("button", { name: "Selected VM", exact: true }).click();
  const tabs = page.getByRole("navigation", { name: "VM sections" }),
    menu = page.getByRole("navigation", { name: "Automation items" });
  await tabs.getByRole("button", { name: "Automation" }).click();
  await expect(
    page.getByText("Backup pool offline", { exact: true }),
  ).toBeVisible();
  await menu.getByRole("button", { name: /^Snapshot schedule/ }).click();
  await expect(
    page.getByText("Selected snapshot run", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("Backup pool offline", { exact: true }),
  ).toHaveCount(0);
  await expect(page.getByText("Foreign run", { exact: true })).toHaveCount(0);
  await page.getByRole("button", { name: "Open task", exact: true }).click();
  await expect(
    page
      .getByRole("navigation", { name: "VM tasks" })
      .getByRole("button", { name: /Create disk snapshot/ }),
  ).toHaveAttribute("aria-current", "true");
  await expect(page.getByRole("article")).toContainText(job);
  await tabs.getByRole("button", { name: "Automation" }).click();
  await menu.getByRole("button", { name: /^Startup dependencies/ }).click();
  await expect(
    page.getByRole("button", { name: "Review dependency startup" }),
  ).toBeDisabled();
  await expect(
    page.locator(".avm-guidance").filter({ hasText: "native autostart" }),
  ).toContainText("Database VM");
  await menu.getByRole("button", { name: /^Database VM/ }).click();
  await expect(page.getByText("192.0.2.10:443", { exact: true })).toBeVisible();
  await expect(page.getByText("36", { exact: true })).toBeVisible();
  await page
    .getByRole("button", { name: "Open prerequisite startup settings" })
    .click();
  await expect(
    page.getByRole("heading", { name: "Database VM", exact: true }),
  ).toBeVisible();
  await expect(page.getByLabel("Guest address", { exact: true })).toHaveValue(
    "192.0.2.10:443",
  );
  await expect(page.getByLabel(/Selected VM.*already depends/)).toBeDisabled();
  expect(lookups).toBe(1);
  expect(requests).toEqual([]);
});

test("activity keeps inspections with their task across polling and selection changes", async ({
  page,
}) => {
  const second = "22222222",
    first = "11111111",
    other = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee";
  const a = {
    id: first,
    state: "recovery_required",
    stage: "interrupted",
    plan: { change: { vmId: uuid, kind: "disk.grow" } },
  };
  const b = {
    id: second,
    state: "queued",
    stage: "waiting",
    plan: { change: { vmId: uuid, kind: "disk.grow" } },
  };
  const foreign = {
    id: "not-in-this-VM",
    state: "succeeded",
    stage: "complete",
    plan: { change: { vmId: other, kind: "disk.grow" } },
  };
  const posts: string[] = [];
  let reads = 0,
    delay = false,
    resolve!: () => void;
  await page.clock.install();
  await page.route("**/api.php*", async (r) => {
    if (r.request().method() === "POST") {
      const body = JSON.parse(
        new URLSearchParams(r.request().postData()!).get("payload")!,
      );
      posts.push(body.action + ":" + body.jobId);
      expect(body.action).toBe("inspect");
      if (delay) await new Promise<void>((done) => (resolve = done));
      return r.fulfill({
        json: { revision: "rev-A", outcomes: { live: "verified" } },
      });
    }
    if (new URL(r.request().url()).searchParams.get("resource") === "tasks") {
      reads++;
      return r.fulfill({ json: [a, b, foreign] });
    }
    return r.fallback();
  });
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("navigation", { name: "VM sections" })
    .getByRole("button", { name: "Activity" })
    .click();
  const menu = page.getByRole("navigation", { name: "VM tasks" }),
    panel = page.getByRole("article");
  await expect(menu.getByRole("button")).toHaveCount(2);
  await expect(
    panel.getByRole("button", { name: "Acknowledge inspected outcome" }),
  ).toBeVisible();
  let before = reads;
  b.stage = "changed";
  await page.clock.runFor(3250);
  await expect.poll(() => reads).toBeGreaterThan(before);
  await expect(
    panel.getByRole("button", { name: "Acknowledge inspected outcome" }),
  ).toBeVisible();
  await menu.getByRole("button", { name: new RegExp(second) }).click();
  await expect(
    panel.getByRole("button", { name: "Cancel queued task" }),
  ).toBeVisible();
  await expect(
    panel.getByRole("button", { name: "Acknowledge inspected outcome" }),
  ).toHaveCount(0);
  delay = true;
  await menu.getByRole("button", { name: new RegExp(first) }).click();
  await expect.poll(() => posts.length).toBe(2);
  await menu.getByRole("button", { name: new RegExp(second) }).click();
  resolve();
  await expect(panel).toContainText(second);
  b.state = "running";
  b.stage = "applying";
  before = reads;
  await page.clock.runFor(3500);
  await expect.poll(() => reads).toBeGreaterThan(before);
  await expect(panel).toContainText(
    "Cancellation is only available while a task is queued.",
  );
  await expect(
    panel.getByRole("button", { name: "Cancel queued task" }),
  ).toHaveCount(0);
  await expect(
    panel.getByRole("button", { name: "Acknowledge inspected outcome" }),
  ).toHaveCount(0);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
  expect(posts).toEqual(["inspect:" + first, "inspect:" + first]);
});

test("global categories retain drafts and show saved values until explicit Apply", async ({
  page,
}) => {
  let posts = 0;
  page.on("request", (r) => {
    if (r.url().includes("/api.php") && r.method() === "POST") posts++;
  });
  await page.route("**/api.php?resource=status", route => route.fulfill({
    json: { compatible: true, platform: { unraid: "7.3.4", distribution: "unraid-os", base: "slackware" } },
  }));
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  const nav = page.getByRole("navigation", { name: "Settings sections" }),
    facts = page.getByRole("region", { name: "Saved values" }),
    apply = page.getByRole("button", { name: "Apply changes", exact: true });
  const choose = (name: string) =>
    nav.getByRole("button", { name, exact: true }).click();
  await expect(facts).toContainText("7.3.4");
  await expect(facts).toContainText("slackware");
  for (const category of [
    "General",
    "Storage",
    "Monitoring",
    "Persistent history",
    "Logging & Diagnostics",
    "Backups & Snapshots",
    "Templates & Provisioning",
    "Notifications",
    "Hosts & Connections",
  ]) {
    await choose(category);
    await expect(
      nav.getByRole("button", { name: category, exact: true }),
    ).toHaveAttribute("aria-current", "true");
    await expect(
      page.getByRole("heading", { name: category, exact: true }),
    ).toBeVisible();
    await expect(facts).toBeVisible();
    await expect(apply).toBeDisabled();
  }
  expect(
    (await page.locator("form.avm-settings").boundingBox())!.width,
  ).toBeGreaterThan(1160);
  await choose("Persistent history");
  await expect(
    page.getByLabel("Store metric history on a pool"),
  ).toBeEnabled();
  await expect(
    page.getByText(
      "Choose a telemetry pool here or set a state directory in Storage.",
      { exact: true },
    ),
  ).toBeVisible();
  await choose("Storage");
  await page
    .getByLabel("State directory", { exact: true })
    .fill("/mnt/ssd-pool/avm/state");
  await expect(facts).not.toContainText("/mnt/ssd-pool/avm/state");
  await choose("Persistent history");
  await page.getByLabel("Store metric history on a pool").check();
  await expect(facts).toContainText("Disabled");
  await expect(
    page.getByText("Unsaved changes · Storage, Persistent history", {
      exact: true,
    }),
  ).toBeVisible();
  expect(posts).toBe(0);
  await apply.click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  await expect(facts).toContainText("/mnt/ssd-pool/avm/state");
  await expect(facts).toContainText("Enabled");
  await expect(apply).toBeDisabled();
  expect(posts).toBe(1);
});

test("storage restrictions refer to the affected saved path and preserve unrelated edits", async ({
  page,
}) => {
  const stored = {
    version: 1,
    revision: "revA",
    stateDirectory: "/mnt/fast/avm/state",
    backupDirectory: "/mnt/bulk/avm/backup",
    monitoring: true,
    sampleSeconds: 60,
    enabled: true,
    allowChanges: true,
    history: false,
    logging: true,
    notifications: false,
    organization: {},
  };
  await page.route("**/api.php?resource=settings", (r) =>
    r.fulfill({ json: stored }),
  );
  let reads = 0;
  await page.route("**/api.php?resource=settings-storage", (r) => {
    reads++;
    return r.fulfill({
      json: {
        revision: stored.revision,
        failures: { backupDirectory: "pool is read-only" },
        stateChangeBlocked: "recovery_pending",
      },
    });
  });
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  const nav = page.getByRole("navigation", { name: "Settings sections" }),
    facts = page.getByRole("region", { name: "Saved values" }),
    apply = page.getByRole("button", { name: "Apply changes", exact: true });
  await nav.getByRole("button", { name: "Storage", exact: true }).click();
  await expect(facts).toContainText(
    "Default backup directory · pool is read-only",
  );
  await expect(facts).toContainText(
    "Resolve unfinished tasks and retire managed snapshots",
  );
  await page
    .getByLabel("State directory", { exact: true })
    .fill("/mnt/ssd/other");
  await expect(apply).toBeDisabled();
  await page
    .getByLabel("State directory", { exact: true })
    .fill(stored.stateDirectory);
  await nav.getByRole("button", { name: "Monitoring", exact: true }).click();
  await page.getByLabel("Sample interval in seconds").fill("15");
  await expect(apply).toBeEnabled();
  await expect(facts).toContainText("60");
  expect(reads).toBe(1);
  await nav
    .getByRole("button", { name: "Templates & Provisioning", exact: true })
    .click();
  await page
    .getByLabel("Template directory", { exact: true })
    .fill(stored.backupDirectory + "/templates");
  await expect(
    page.getByText(
      /Default backup directory \/ Template directory|Template directory \/ Default backup directory/,
    ),
  ).toContainText("separate directories");
  await expect(apply).toBeDisabled();
  await page
    .getByLabel("Template directory", { exact: true })
    .fill("/boot/plugins/templates");
  await expect(
    page.getByText(/Template directory · Use a directory inside/),
  ).toBeVisible();
  await page
    .getByLabel("Template directory", { exact: true })
    .fill("/mnt/bulk/templates");
  await expect(apply).toBeEnabled();
  await page.getByRole("button", { name: "Discard edits and reload" }).click();
  await expect(
    page.getByLabel("Template directory", { exact: true }),
  ).toHaveValue("");
  await nav.getByRole("button", { name: "Monitoring", exact: true }).click();
  await expect(page.getByLabel("Sample interval in seconds")).toHaveValue("60");
});

test("global settings keep invalid hidden fields and rejected writes reviewable", async ({
  page,
}) => {
  let posts = 0;
  await page.route("**/api.php", (r) => {
    posts++;
    return r.fulfill({
      status: 409,
      json: { error: "settings changed; refresh before applying" },
    });
  });
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  const nav = page.getByRole("navigation", { name: "Settings sections" }),
    apply = page.getByRole("button", { name: "Apply changes", exact: true });
  await nav.getByRole("button", { name: "Monitoring", exact: true }).click();
  await page.getByLabel("Sample interval in seconds").fill("8");
  await nav.getByRole("button", { name: "General", exact: true }).click();
  await expect(
    page.getByText(
      "Monitoring · Enter a whole interval from 10 to 3600 seconds.",
      { exact: true },
    ),
  ).toBeVisible();
  await expect(apply).toBeDisabled();
  await nav.getByRole("button", { name: "Monitoring", exact: true }).click();
  await page.getByLabel("Sample interval in seconds").fill("30");
  await apply.click();
  await expect(
    page.getByText("settings changed; refresh before applying", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(page.getByLabel("Sample interval in seconds")).toHaveValue("30");
  await expect(
    page.getByRole("region", { name: "Saved values" }),
  ).toContainText("60");
  await page.getByRole("button", { name: "Discard edits and reload" }).click();
  await expect(page.getByLabel("Sample interval in seconds")).toHaveValue("60");
  expect(posts).toBe(1);
});

test("debug and pairing use saved settings and never start on category selection", async ({
  page,
}) => {
  let writes = 0;
  await page.route("**/api.php?resource=settings", (r) =>
    r.fulfill({
      json: {
        revision: "r1",
        version: 1,
        enabled: true,
        allowChanges: false,
        logging: false,
        stateDirectory: "",
        monitoring: false,
        history: false,
        sampleSeconds: 90,
        notifications: true,
        organization: {},
      },
    }),
  );
  await page.route("**/api.php?resource=status", (r) =>
    r.fulfill({
      json: { compatible: true, notificationStatus: "storage_blocked" },
    }),
  );
  page.on("request", (r) => {
    if (r.url().includes("/api.php") && r.method() === "POST") writes++;
  });
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  const nav = page.getByRole("navigation", { name: "Settings sections" });
  await nav
    .getByRole("button", { name: "Logging & Diagnostics", exact: true })
    .click();
  await page.getByLabel("Record ordinary logs").check();
  await expect(
    page.getByRole("button", { name: "Enable debug for 15 minutes" }),
  ).toBeDisabled();
  await expect(
    page.getByText(
      "Enable ordinary logging and apply the change before starting debug logging.",
      { exact: true },
    ),
  ).toBeVisible();
  await nav
    .getByRole("button", { name: "Hosts & Connections", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "Prepare offline relocation key" }),
  ).toBeDisabled();
  await nav.getByRole("button", { name: "Notifications", exact: true }).click();
  await expect(
    page.getByRole("region", { name: "Saved values" }),
  ).toContainText("Delivery blocked. Select RAM or a direct pool");
  expect(writes).toBe(0);
});

test("edit a running VM's saved RAM, CPU and VLAN through review and explicit save", async ({
  page,
}) => {
  const mac = "52:54:00:12:34:56";
  const d = {
    ...definition,
    memoryKiB: 2097152,
    maxMemoryKiB: 6291456,
    nics: [
      {
        mac,
        type: "direct",
        hostDevice: "bond0",
        model: "virtio-net",
        link: "up",
      },
    ],
  };
  const vm = {
    uuid,
    name: "Hardware fixture",
    state: "running",
    saved: d,
    active: d,
    revision: "x",
    capabilities: Object.fromEntries(
      ["cpu.assign", "memory.assign", "nic.source"].map((k) => [
        k,
        { available: true, modes: ["config"] },
      ]),
    ),
  };
  await page.route("**/api.php?resource=settings", (r) =>
    r.fulfill({
      json: {
        enabled: true,
        allowChanges: true,
        stateDirectory: "/mnt/test/state",
        organization: {},
      },
    }),
  );
  await page.route("**/api.php?resource=vms", (r) => r.fulfill({ json: [vm] }));
  await page.route("**/api.php?resource=networks", (r) =>
    r.fulfill({
      json: {
        interfaces: [
          { name: "br0", bridge: true },
          { name: "bond0", direct: true },
          { name: "bond0.23", direct: true, parent: "bond0", vlan: 23 },
          { name: "tap0" },
        ],
      },
    }),
  );
  const changes: any[] = [];
  const submitted: string[] = [];
  await page.route("**/api.php", (r) => {
    const b = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload")!,
    );
    if (b.action === "submit") {
      submitted.push(b.planId);
      return r.fulfill({ json: { id: "job" } });
    }
    expect(b.action).toBe("plan");
    changes.push(b.change);
    return r.fulfill({
      json: {
        id: "p" + changes.length,
        expires: new Date(Date.now() + 60000).toISOString(),
        change: b.change,
        before: { change: "Saved definition reviewed" },
      },
    });
  });
  await page.reload();
  await page
    .getByRole("button", { name: "Hardware fixture", exact: true })
    .click();
  await page.locator(".avm-native-menu > summary").click();
  await expect(
    page.getByRole("link", { name: "Edit full VM configuration in Unraid" }),
  ).toHaveAttribute("href", "/VMs/UpdateVM?uuid=" + uuid);
  await page.getByRole("button", { name: "Hardware", exact: true }).click();
  await page.getByLabel("Assigned vCPUs").fill("6");
  await page.getByRole("button", { name: "Review processor change" }).click();
  await expect(
    page.getByRole("button", { name: "Save processor settings" }),
  ).toBeEnabled();
  await page
    .getByRole("navigation", { name: "Hardware sections" })
    .getByRole("button", { name: /Memory/ })
    .click();
  const start = page.getByLabel("Startup memory", { exact: true }),
    maximum = page.getByLabel("Maximum memory", { exact: true });
  await expect(start).toHaveValue("2048");
  await expect(maximum).toHaveValue("6144");
  await start.selectOption("custom");
  await page.getByLabel("Startup memory · Unit",{exact:true}).selectOption("MiB");
  await page.getByLabel("Startup memory · Custom size",{exact:true}).fill("7200");
  await expect(
    page.getByRole("button", { name: "Review memory change" }),
  ).toBeDisabled();
  await maximum.selectOption("8192");
  await page.getByRole("button", { name: "Review memory change" }).click();
  await expect(
    page.getByRole("button", { name: "Save memory settings" }),
  ).toBeVisible();
  await start.selectOption("4096");
  await expect(
    page.getByRole("button", { name: "Save memory settings" }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "Network", exact: true }).click();
  const network = page.getByLabel("Destination network", { exact: true });
  await expect(network).toHaveValue("direct:bond0");
  await expect(network.locator("option")).toHaveText([
    "bond0 · Direct interface · Saved",
    "br0 · Bridge",
    "bond0.23 · VLAN 23 · bond0",
  ]);
  await network.selectOption("bridge:br0");
  await page.getByRole("button", { name: "Review network change" }).click();
  await expect(
    page.getByRole("button", { name: "Save network connection" }),
  ).toBeVisible();
  await network.selectOption("direct:bond0.23");
  await expect(
    page.getByRole("button", { name: "Save network connection" }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "Review network change" }).click();
  expect(submitted).toEqual([]);
  await page.getByRole("button", { name: "Save network connection" }).click();
  await expect.poll(() => submitted).toEqual(["p4"]);
  expect(
    changes.map((c) => [c.kind, c.mode, c.value, c.extra || "", c.target]),
  ).toEqual([
    ["cpu.assign", "config", "6", "", ""],
    ["memory.assign", "config", "7200", "8192", ""],
    ["nic.source", "config", "br0", "bridge", mac],
    ["nic.source", "config", "bond0.23", "direct", mac],
  ]);
});

test("blocked files and TPM templates report their own reasons and cannot submit", async ({
  page,
}) => {
  const id = "b".repeat(32);
  await page.route("**/api.php?resource=settings", (r) =>
    r.fulfill({
      json: {
        enabled: true,
        allowChanges: true,
        organization: {},
        templateDirectory: "/mnt/test/library",
        instanceDirectory: "/mnt/test/new",
        stateDirectory: "/mnt/test/state",
        transferDirectory: "/mnt/test/transfer",
        backupDirectory: "/mnt/test/backups",
      },
    }),
  );
  await page.route("**/api.php?resource=backups", (r) =>
    r.fulfill({
      json: {
        directory: "/mnt/test/backups",
        sets: [
          {
            id,
            vmId: uuid,
            vmName: "Protected guest",
            mode: "stopped-full",
            status: "completed",
            recoveryRoles: ["nvram", "swtpm"],
          },
        ],
      },
    }),
  );
  await page.route("**/api.php?resource=templates", (r) =>
    r.fulfill({ json: { directory: "/mnt/test/library", sets: [] } }),
  );
  await page.route("**/api.php?resource=transfers", (r) =>
    r.fulfill({
      json: {
        directory: "/mnt/test/transfer",
        entries: [],
        unavailable: [
          {
            name: "legacy.ova",
            format: "ova",
            fileBytes: 4096,
            modified: "2026-11-14T12:00:00Z",
            blocked:
              "Unpack the OVA into the transfer directory and select its OVF descriptor.",
          },
        ],
      },
    }),
  );
  await page.reload();
  await page.getByRole("button", { name: "Templates", exact: true }).click();
  await page
    .getByRole("button", { name: /Protected guest Source backup/ })
    .click();
  await expect(
    page.getByText(/This set contains additional recovery state.*nvram, swtpm/),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Review template creation" }),
  ).toBeDisabled();
  await page
    .getByRole("button", { name: "Import / Export", exact: true })
    .click();
  await page.getByRole("button", { name: /legacy.ova/ }).click();
  await expect(
    page.getByRole("button", { name: "Review import" }),
  ).toBeDisabled();
  await expect(page.getByText(/Unpack the OVA/)).toBeVisible();
  await page.setViewportSize({ width: 390, height: 800 });
  expect(
    await page
      .locator(".avm-library-record")
      .evaluate((n) => n.scrollWidth <= n.clientWidth + 1),
  ).toBeTruthy();
});

test("live bridge and access VLAN reviews follow the selected NIC, destination and scope", async ({
  page,
}) => {
  const mac = "52:54:00:42:00:17";
  const nic = {
    mac,
    type: "bridge",
    bridge: "br-test",
    model: "virtio",
    link: "up",
    bridgePort: { vlan: 23 },
  };
  const vm = {
    uuid,
    name: "Switch lab",
    state: "running",
    revision: "one",
    saved: { ...definition, nics: [nic] },
    active: {
      ...definition,
      nics: [{ ...nic, bridgePort: { vlan: 23, tap: "vnet4" } }],
    },
    capabilities: {
      "nic.bridge": { available: true, modes: ["config", "live", "both"] },
      "nic.source": { available: true, modes: ["config"] },
    },
  };
  await page.route("**/api.php?resource=settings", (r) =>
    r.fulfill({
      json: {
        enabled: true,
        allowChanges: true,
        stateDirectory: "/mnt/test/state",
        organization: {},
      },
    }),
  );
  await page.route("**/api.php?resource=vms", (r) => r.fulfill({ json: [vm] }));
  await page.route("**/api.php?resource=networks", (r) =>
    r.fulfill({
      json: {
        interfaces: [
          { name: "br-test", bridge: true, accessVLAN: true },
          { name: "br-flat", bridge: true },
          { name: "bond0.23", direct: true, vlan: 23, parent: "bond0" },
          { name: "vnet4", master: "br-test" },
        ],
      },
    }),
  );
  const changes: any[] = [];
  const submissions: string[] = [];
  await page.route("**/api.php", (r) => {
    const b = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload")!,
    );
    if (b.action === "submit") {
      submissions.push(b.planId);
      return r.fulfill({ json: { id: "job" } });
    }
    expect(b.action).toBe("plan");
    changes.push(b.change);
    return r.fulfill({
      json: {
        id: "plan" + changes.length,
        expires: new Date(Date.now() + 60000).toISOString(),
        change: b.change,
        before: {
          change:
            b.change.mode +
            " · br-test · VLAN 23 → " +
            b.change.value +
            (b.change.extra ? " · VLAN " + b.change.extra : ""),
        },
      },
    });
  });
  await page.reload();
  await page.getByRole("button", { name: "Switch lab", exact: true }).click();
  await page.getByRole("button", { name: "Network", exact: true }).click();
  const source = page.getByLabel("Destination network", { exact: true }),
    scope = page.getByLabel("Apply network change", { exact: true }),
    tag = page.getByLabel("Access VLAN (optional)", { exact: true }),
    review = page.getByRole("button", { name: "Review network change" });
  await expect(scope.locator("option")).toHaveText([
    "Apply live",
    "Apply live and save",
    "Save for next full stop/start",
  ]);
  await expect(scope).toHaveValue("both");
  await expect(tag).toHaveValue("23");
  await expect(review).toBeDisabled();
  await scope.selectOption("live");
  await tag.fill("4095");
  await expect(review).toBeDisabled();
  await tag.fill("77");
  await review.click();
  await expect(
    page.getByRole("button", { name: "Switch live network", exact: true }),
  ).toBeVisible();
  await page
    .locator("section.avm-card")
    .filter({ has: tag })
    .screenshot({ path: "dist/live-network-review.png" });
  await source.selectOption("direct:bond0.23");
  await expect(
    page.getByRole("button", { name: "Switch live network", exact: true }),
  ).toHaveCount(0);
  await expect(scope.locator("option")).toHaveText([
    "Save for next full stop/start",
  ]);
  await expect(tag).toBeHidden();
  await expect(
    page.getByText(/This adapter cannot be safely reconnected live/),
  ).toBeVisible();
  await source.selectOption("bridge:br-flat");
  await expect(tag).toBeHidden();
  await scope.selectOption("both");
  await review.click();
  await page
    .getByRole("button", { name: "Switch live network and save", exact: true })
    .click();
  await expect.poll(() => submissions).toEqual(["plan2"]);
  expect(changes).toEqual([
    {
      kind: "nic.bridge",
      vmId: uuid,
      mode: "live",
      target: mac,
      value: "br-test",
      extra: "77",
    },
    {
      kind: "nic.bridge",
      vmId: uuid,
      mode: "both",
      target: mac,
      value: "br-flat",
      extra: "",
    },
  ]);
});

test("running direct adapter renders Network with null live modes and supports a new VLAN adapter", async ({
  page,
}) => {
  await enableChanges(page);
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await networkVM(page, { direct: true });
  await expect(
    page.getByRole("heading", { name: "Edit network connection" }),
  ).toBeVisible();
  await expect(
    page.getByText(/This adapter cannot be safely reconnected live/),
  ).toBeVisible();
  await deviceChoice(page, "Network", "Add network adapter").click();
  const dest = page.getByLabel("Destination network", { exact: true }),
    tag = page.getByLabel("Access VLAN (optional)", { exact: true }),
    mode = page.getByLabel("Adapter apply mode", { exact: true }),
    review = page.getByRole("button", { name: "Review adapter change" });
  await dest.selectOption("br0");
  await expect(mode).toHaveValue("both");
  await tag.fill("4095");
  await expect(review).toBeDisabled();
  await tag.fill("23");
  const changes: any[] = [];
  await page.route("**/api.php", async (r) => {
    const payload = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload")!,
    );
    expect(payload.action).toBe("plan");
    changes.push(payload.change);
    await r.fulfill({
      json: {
        change: payload.change,
        id: "p" + changes.length,
        beforeScopes: { live: { value: "absent" } },
        expires: new Date(Date.now() + 120000).toISOString(),
      },
    });
  });
  await review.click();
  const apply = page.getByRole("button", {
    name: "Apply reviewed adapter change",
  });
  await expect(apply).toBeVisible();
  expect(changes[0].accessVLAN).toBe(23);
  await dest.selectOption("bond0.23");
  await expect(tag).toBeHidden();
  await expect(apply).toHaveCount(0);
  await mode.selectOption("live");
  await expect(
    page.getByText(/This VM has a prepared slot for live attachment/),
  ).toBeVisible();
  await review.click();
  await expect(apply).toBeVisible();
  expect(changes[1]).toMatchObject({
    networkType: "direct",
    value: "bond0.23",
    mode: "live",
  });
  expect(changes[1].accessVLAN).toBeUndefined();
  await page
    .getByRole("region", { name: "Add network adapter" })
    .screenshot({ path: "dist/attach-network-vlan.png" });
  await page.getByRole("button", { name: "Refresh network choices" }).click();
  await expect(apply).toHaveCount(0);
  expect(errors).toEqual([]);
});

test("adding a NIC explains next-start-only slots and recovers from a host network read failure", async ({
  page,
}) => {
  await enableChanges(page);
  await networkVM(page, { direct: true, activeSlots: [] });
  await page.route(
    "**/api.php?resource=networks",
    (route) => route.fulfill({ status: 503, json: { error: "unavailable" } }),
    { times: 1 },
  );
  await deviceChoice(page, "Network", "Add network adapter").click();
  await expect(
    page.getByText(/Host networks could not be loaded/),
  ).toBeVisible();
  const review = page.getByRole("button", { name: "Review adapter change" });
  await expect(review).toBeDisabled();
  await page.getByRole("button", { name: "Refresh network choices" }).click();
  await page
    .getByLabel("Destination network", { exact: true })
    .selectOption("bond0.23");
  await expect(
    page.getByLabel("Adapter apply mode").locator("option"),
  ).toHaveText(["Save for next full stop/start"]);
  await expect(
    page.getByText(/Live attachment requires a free prepared PCI slot/),
  ).toBeVisible();
  await expect(review).toBeEnabled();
});

test("adding a NIC without a prepared slot keeps Network visible and explains the block", async ({
  page,
}) => {
  await enableChanges(page);
  await networkVM(page, { direct: true, activeSlots: [], savedSlots: [] });
  await deviceChoice(page, "Network", "Add network adapter").click();
  await page
    .getByLabel("Destination network", { exact: true })
    .selectOption("bond0.23");
  await expect(
    page.getByText(/Prepare a free guest PCI slot in Unraid/),
  ).toBeVisible();
  await expect(
    page.getByLabel("Adapter apply mode").locator("option"),
  ).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "Review adapter change" }),
  ).toBeDisabled();
});

async function removalVM(page: Page, fixed: boolean) {
  const nic = {
    mac: "02:11:22:33:44:55",
    type: "direct",
    bridge: "",
    hostDevice: "uplink.23",
    address: "0000:01:00.0",
    model: "virtio",
    detachable: true,
    link: "up",
  };
  const tagged = {
    ...nic,
    mac: "02:11:22:33:44:56",
    type: "bridge",
    bridge: "br-vlan",
    hostDevice: "",
    address: "0000:02:00.0",
    bridgePort: { vlan: 23 },
  };
  await page.route("**/api.php?resource=vms", (r) =>
    r.fulfill({
      json: [
        {
          uuid,
          name: "Removal lab",
          state: "running",
          revision: "1",
          saved: { ...definition, nics: fixed ? [nic] : [nic, tagged] },
          active: {
            ...definition,
            nics: fixed
              ? [
                  {
                    ...nic,
                    detachable: false,
                    detachReason:
                      "This PCI slot does not support live removal in Advanced VM.",
                  },
                ]
              : [nic, tagged],
          },
          capabilities: {
            "nic.detach": {
              available: true,
              modes: fixed ? ["config"] : ["live", "both", "config"],
            },
          },
        },
      ],
    }),
  );
  await page.route("**/api.php?resource=networks", (r) =>
    r.fulfill({
      json: {
        interfaces: [
          { name: "uplink.23", vlan: 23, parent: "uplink", direct: true },
        ],
      },
    }),
  );
  await openInventory(page);
  await page.getByRole("button", { name: "Removal lab", exact: true }).click();
  await page.getByRole("button", { name: "Network", exact: true }).click();
  await openComponentSettings(page, "Remove network adapter");
  return page.getByRole("region", {
    name: "Remove network adapter",
    exact: true,
  });
}
test("removing a direct or bridged VLAN adapter binds the reviewed network and scope", async ({
  page,
}) => {
  await enableChanges(page);
  const card = await removalVM(page, false);
  const mode = card.getByLabel("Adapter apply mode");
  await expect(card).toContainText("uplink.23 · VLAN 23 · uplink");
  await expect(card).toContainText("Live removal is available");
  await expect(mode).toHaveValue("config");
  const plans: any[] = [];
  const submissions: any[] = [];
  await page.route("**/api.php", async (r) => {
    const b = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload")!,
    );
    if (b.action === "submit") {
      submissions.push(b.planId);
      return r.fulfill({ json: { id: "task" } });
    }
    if (b.action !== "plan") return r.fallback();
    plans.push(b.change);
    return r.fulfill({
      json: {
        id: "review-" + plans.length,
        change: b.change,
        expires: new Date(Date.now() + 120000).toISOString(),
        beforeScopes: {
          live: { value: "present" },
          config: { value: "present" },
        },
      },
    });
  });
  const apply = card.getByRole("button", {
    name: "Apply reviewed adapter change",
  });
  await mode.selectOption("both");
  await card.getByRole("button", { name: "Review adapter change" }).click();
  await expect(apply).toBeVisible();
  expect(plans[0]).toMatchObject({
    kind: "nic.detach",
    mode: "both",
    networkType: "direct",
    value: "uplink.23",
    target: "02:11:22:33:44:55",
    extra: "0000:01:00.0",
  });
  await card.screenshot({ path: "dist/remove-network-vlan.png" });
  await mode.selectOption("live");
  await expect(apply).toHaveCount(0);
  await expect(card).toContainText("The saved adapter returns");
  await deviceChoice(page, "Network", "02:11:22:33:44:56").click();
  await openComponentSettings(page, "Remove network adapter");
  await expect(card).toContainText("br-vlan · VLAN 23");
  await card.getByRole("button", { name: "Review adapter change" }).click();
  await apply.click();
  expect(plans[1]).toMatchObject({
    kind: "nic.detach",
    mode: "config",
    networkType: "bridge",
    accessVLAN: 23,
    value: "br-vlan",
    target: "02:11:22:33:44:56",
  });
  expect(submissions).toEqual(["review-2"]);
});
test("a fixed PCI slot on the last VLAN adapter explains next-start removal", async ({
  page,
}) => {
  await enableChanges(page);
  const card = await removalVM(page, true);
  await expect(
    card.getByLabel("Adapter apply mode").locator("option"),
  ).toHaveText(["Remove from the saved configuration"]);
  await expect(card).toContainText(
    "This PCI slot does not support live removal",
  );
  await expect(card).toContainText(
    "The running VM keeps its connection until a full stop and start.",
  );
  await expect(card).toContainText("last network adapter");
  await expect(
    card.getByRole("button", { name: "Review adapter change" }),
  ).toBeEnabled();
});

test("VM charts distinguish vCPU time, memory, traffic and replaced disks", async ({
  page,
}) => {
  await page.route("**/api.php?*resource=metric-range", (r) => {
    const epoch = Date.parse("2026-11-16T12:00:00Z");
    const data = [0, 1].map((i) => ({
      at: new Date(epoch + i * 60000).toISOString(),
      data: {
        [uuid]: {
          "cpu.time": i * 120e9,
          "vcpu.time.sum": i * 60e9,
          "vcpu.current": 4,
          "balloon.available": 2097152,
          "balloon.usable": 524288,
          "balloon.current": 2097152,
          "balloon.rss": 1048576,
          "balloon.last-update": epoch / 1000 + i * 60,
          "net.0.identity": 17,
          "net.0.rx.bytes": i * 61440,
          "net.0.tx.bytes": i * 122880,
          "block.0.identity": 10 + i,
          "block.0.rd.bytes": i * 120000,
          "block.0.wr.bytes": i * 240000,
        },
      },
    }));
    return r.fulfill({ json: { samples: data } });
  });
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  const section = (name: string) =>
    page
      .locator(".avm-trend")
      .filter({ has: page.getByRole("heading", { name, exact: true }) });
  await expect(section("CPU utilization history").locator("dd")).toHaveText(
    "25.0%",
  );
  await expect(section("Memory usage").locator("dd")).toHaveText([
    "2.0 GiB",
    "1.5 GiB",
    "1.0 GiB",
    "1.0 GiB",
  ]);
  await expect(section("Network traffic").locator("dd")).toHaveText([
    "1 KiB/s",
    "2 KiB/s",
  ]);
  await expect(section("Disk I/O").locator("dd")).toHaveText([
    "unavailable",
    "unavailable",
  ]);
  const slider = page.getByRole("slider", { name: "Inspect sample" });
  await slider.focus();
  await slider.press("Home");
  await expect(section("CPU utilization history").locator("dd")).toHaveText(
    "unavailable",
  );
  await slider.press("End");
  await expect(section("Network traffic").locator("dd")).toHaveText([
    "1 KiB/s",
    "2 KiB/s",
  ]);
});

test("VM notes survive navigation and pool writes have an independent twelve-hour default", async ({
  page,
}) => {
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page.locator("summary").filter({hasText:/^Organization/}).click();
  await page
    .getByLabel("VM notes", { exact: true })
    .fill("Test maintenance on Sunday");
  await page.getByRole("button", { name: "Save organization" }).click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  await page.getByRole("button", { name: "Back to overview" }).click();
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await expect(page.getByLabel("VM notes")).toHaveValue(
    "Test maintenance on Sunday",
  );
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Persistent history" })
    .click();
  const hours = page.getByLabel("Pool write interval (minutes)");
  await expect(hours).toHaveValue("720");
  await hours.fill("0");
  await expect(
    page.getByRole("button", { name: "Apply changes", exact: true }),
  ).toBeDisabled();
  await hours.fill("18");
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  await expect(
    page.getByLabel("Store metric history on a pool"),
  ).not.toBeChecked();
});

test("a changing balloon is shown separately from saved VM memory", async ({ page }) => {
  await diskVM(page);
  await page.getByRole("navigation", {name: "VM sections"}).getByRole("button", {name: "Summary", exact: true}).click();
  const resources = page.locator(".avm-summary-config");
  await expect(resources.locator("dt").filter({hasText: "Configured memory"}).locator("+ dd")).toHaveText("8 GiB");
  await expect(resources.locator("dt").filter({hasText: "Assigned memory"}).locator("+ dd")).toHaveText("4 GiB");
  await expect(resources.getByText("At next full start")).toHaveCount(0);
});

test("the three chart windows read stored data with collection off", async ({page}) => {
  const periods = new Map([["1h", 1], ["24h", 24], ["7d", 168]]);
  const windows: string[] = [];
  await page.route("**/api.php?resource=settings", route => route.fulfill({json: {
    enabled:true, monitoring:false, stateDirectory:"/mnt/test/state",
    sampleSeconds:60, history:false, organization:{},
  }}));
  await page.route("**/api.php?*resource=metric-range", route => {
    const query = new URL(route.request().url()).searchParams;
    expect(query.get("source")).toBe("all");
    expect(query.get("vmId")).toBe(uuid);
    const window = query.get("window")!;
    const hours = periods.get(window)!;
    windows.push(window);
    const end = Date.parse("2026-11-16T12:00:00Z");
    const at = end - hours * 1800000;
    const counters = (time: number) => ({[uuid]: {"vcpu.current": 2, "cpu.time":time}});
    return route.fulfill({json:{start:new Date(end-hours*3600000).toISOString(), end:new Date(end).toISOString(),
      bucketSeconds:hours*10,samples:[{at:new Date(at).toISOString(),data:counters(60e9),
        prior:{at:new Date(at-60000).toISOString(),data:counters(0)}}]}});
  });
  await openInventory(page);
  await page.getByRole("button",{name:"Home services",exact:true}).click();
  for (const [i,label] of ["Last hour","Last 24 hours","Last 7 days"].entries()) {
    const control=page.getByRole("button",{name:label,exact:true});
    if (i) await control.click();
    await expect(control).toHaveAttribute("aria-pressed","true");
    await expect(page.getByText("50.0%",{exact:true})).toBeVisible();
    await expect(page.locator(".avm-trend svg")).toHaveCount(4);
  }
  expect(windows).toEqual(["1h","24h","7d"]);
});

test("guest information loads on opening and refreshes while its VM is visible", async ({page}) => {
  await page.route("**/api.php?resource=vms", route => route.fulfill({json:[{
    uuid,name:"Agent fixture",state:"running",revision:"one",
    saved:definition,active:{...definition,hotplug:{agent:true}},capabilities:{},
  }]}));
  await page.clock.install();
  let reads=0;
  await page.route("**/api.php?*resource=guest-details", route => {
    expect(new URL(route.request().url()).searchParams.get("vmId")).toBe(uuid);
    return route.fulfill({json:++reads===1 ? {reported:["hostname","os","interface"],
      hostname:"host-fixture",os:"Test guest",kernel:"6.1",interfaces:[{name:"Ethernet",addresses:["192.0.2.20/24","2001:db8::20/64"]}]} : {reported:[]}});
  });
  await page.reload();
  await page.getByRole("button",{name:"Agent fixture",exact:true}).click();
  await expect(page.getByRole("button",{name:"Read guest details",exact:true})).toHaveCount(0);
  await expect(page.locator(".avm-summary-address")).toContainText("192.0.2.20/24");
  await expect(page.getByText("2001:db8::20/64", {exact:true})).toBeHidden();
  await page.locator(".avm-addresses > summary").press("Enter");
  await expect(page.getByText("2001:db8::20/64", {exact:true})).toBeVisible();
  await expect(page.getByText("host-fixture")).toBeVisible();
  await page.evaluate(() => {
    Object.defineProperty(document, "hidden", {configurable:true,value:true});
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await page.clock.fastForward(125000);
  expect(reads).toBe(1);
  await page.evaluate(() => {
    Reflect.deleteProperty(document, "hidden");
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await expect(page.getByText(/The guest agent did not respond/)).toBeVisible();
  await expect(page.getByText("host-fixture")).toHaveCount(0);
  await page.getByRole("button",{name:"Hardware",exact:true}).click();
  await page.clock.fastForward(125000);
  expect(reads).toBe(2);

});

test("fresh history preference can be saved before a state pool is selected", async ({ page }) => {
  let saved = {version: 1, revision: "new", enabled: true, allowChanges: false,
    stateDirectory: "", monitoring: true, sampleSeconds: 60, history: true,
    historyFlushHours: 12, logging: true, notifications: false, organization: {}};
  await page.route("**/api.php*", async route => {
    const request = route.request();
    if (request.method() === "GET" && new URL(request.url()).searchParams.get("resource") === "settings")
      return route.fulfill({json: saved});
    if (request.method() === "POST") {
      const body = JSON.parse(new URLSearchParams(request.postData() || "").get("payload") || "{}");
      if (body.action === "settings.apply") {
        expect(body.revision).toBe(saved.revision);
        expect(body.settings.stateDirectory).toBe("");
        saved = {...body.settings, revision: "saved"};
        return route.fulfill({json: {changed: true}});
      }
    }
    return route.fallback();
  });
  await page.reload();
  await page.getByRole("button", {name:"Settings",exact:true}).click();
  await page.getByRole("navigation",{name:"Settings sections"}).getByRole("button",{name:"Persistent history"}).click();
  const preference=page.getByLabel("Store metric history on a pool");
  await expect(preference).toBeChecked();
  await expect(page.getByLabel("Pool write interval (minutes)")).toHaveValue("720");
  await expect(page.getByText("Waiting for a telemetry destination",{exact:true})).toBeVisible();
  await preference.uncheck();
  await page.getByRole("button",{name:"Apply changes",exact:true}).click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  expect(saved.history).toBe(false);
});

test("history status shows a committed write, a future round and an editable SSD recommendation", async ({page}) => {
  let saves=0;
  let settings={revision:"pool-1",version:1,enabled:true,allowChanges:false,stateDirectory:"/mnt/test/state",
    monitoring:true,history:true,historyFlushHours:12,sampleSeconds:60,logging:false,notifications:false,organization:{}};
  const last="2026-11-16T12:00:00Z", next="2026-11-16T12:15:00Z";
  await page.route("**/api.php*",async route=>{
    const req=route.request(), resource=new URL(req.url()).searchParams.get("resource");
    if(resource==="settings")return route.fulfill({json:settings});
    if(resource==="history-status")return route.fulfill({json:{revision:settings.revision,lastWrite:last,next,advice:{medium:"ssd",minutes:15}}});
    if(req.method()==="POST"){
      const body=JSON.parse(new URLSearchParams(req.postData()||"").get("payload")||"{}");
      if(body.action==="settings.apply"){
        expect(body.settings.historyFlushHours).toBe(.25);
        expect(body.settings.history).toBe(true);
        saves++;
        settings={...body.settings,revision:"pool-2"};
        return route.fulfill({json:{changed:true}});
      }
    }
    return route.fallback();
  });
  await page.reload();
  await page.getByRole("button",{name:"Settings",exact:true}).click();
  await page.getByRole("navigation",{name:"Settings sections"}).getByRole("button",{name:"Persistent history"}).click();
  const facts=page.locator(".avm-settings-facts");
  const timestamps=await page.evaluate(([a,b])=>[a,b].map(x=>new Date(x).toLocaleString()),[last,next]);
  for(const value of timestamps)await expect(facts.getByText(value,{exact:true})).toBeVisible();
  await expect(facts.getByText("Solid-state pool",{exact:true})).toBeVisible();
  const button=page.getByRole("button",{name:"Use recommended interval"});
  await button.click();
  await expect(page.getByLabel("Pool write interval (minutes)")).toHaveValue("15");
  expect(saves).toBe(0);
  await page.getByRole("button",{name:"Apply changes",exact:true}).click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  expect(saves).toBe(1);
});

test("telemetry storage can use its own pool without a state directory", async ({page}) => {
  let saved = {revision: "one", version: 1, enabled: true, stateDirectory: "", historyDirectory: "",
    monitoring: true, history: true, historyFlushHours: 12, sampleSeconds: 60,
    logging: false, organization: {}, notifications: false, allowChanges: false};
  const destination = "/mnt/fast/unraid-advanced-vm-history";
  await page.route("**/api.php*", async route => {
    const req = route.request(), resource = new URL(req.url()).searchParams.get("resource");
    if (resource === "settings") return route.fulfill({json: saved});
    if (resource === "settings-storage") return route.fulfill({json: {
      revision: saved.revision, failures: {}, historyPools: ["/mnt/fast", "/mnt/cold"]}});
    if (resource === "history-status") return route.fulfill({json: {revision: saved.revision,
      ...(saved.historyDirectory ? {advice: {medium:"ssd", minutes:15}} : {})}});
    if (req.method() === "POST") {
      const body = JSON.parse(new URLSearchParams(req.postData() || "").get("payload") || "{}");
      if (body.action === "settings.apply") {
        expect(body.settings.historyDirectory).toBe(destination);
        expect(body.settings.stateDirectory).toBe("");
        saved = {...body.settings, revision: "two"};
        return route.fulfill({json: {changed: true}});
      }
    }
    return route.fallback();
  });
  await page.reload();
  await page.getByRole("button", {name:"Settings", exact:true}).click();
  await page.getByRole("navigation", {name:"Settings sections"}).getByRole("button", {name:"Persistent history"}).click();
  const picker = page.getByRole("combobox", {name:"Telemetry storage"});
  await picker.selectOption("custom");
  await expect(page.getByLabel("Custom telemetry directory", {exact:true})).toBeVisible();
  await page.getByLabel("Custom telemetry directory", {exact:true}).fill("/boot/history");
  await expect(page.getByRole("button", {name:"Apply changes"})).toBeDisabled();
  await picker.selectOption(destination);
  await expect(page.getByLabel("Custom telemetry directory", {exact:true})).toBeHidden();
  await page.getByRole("button", {name:"Apply changes"}).click();
  await expect(picker).toHaveValue(destination);
  await expect(page.getByRole("button", {name:"Use recommended interval"})).toBeEnabled();
});

test("clicking each location input stages a native folder selection and Escape closes the tree", async ({page}) => {
  await mockHostPathPicker(page);
  await page.reload();
  await page.getByRole("button", {name:"Settings", exact:true}).click();
  const nav = page.getByRole("navigation", {name:"Settings sections"});
  for (const [category, fields] of [
    ["Storage", ["State directory","Default backup directory","Restore directory","Transfer directory"]],
    ["Templates & Provisioning", ["Template directory","Provisioned VM directory"]],
    ["Persistent history", ["Custom telemetry directory"]],
  ] as const) {
    await nav.getByRole("button", {name:category, exact:true}).click();
    if (category === "Persistent history") await page.getByLabel("Telemetry storage").selectOption("custom");
    for (const name of fields) {
      const input = page.getByLabel(name, {exact:true});
      const original = await input.inputValue();
      await expect(page.getByRole("button",{name:/Browse folders/})).toHaveCount(0);
      await input.click();
      await page.getByRole("button",{name:"/mnt/fast/",exact:true}).click();
      await expect(input).toHaveValue(original);
      await page.getByRole("button",{name:"/mnt/fast/VM files/",exact:true}).click();
      await expect(input).toHaveValue("/mnt/fast/VM files");
      await input.press("Escape");
      await expect(page.getByRole("button",{name:"/mnt/fast/VM files/",exact:true})).toHaveCount(0);
      await input.fill(original);
    }
  }
});

test("monitoring off reads guest data once per visit", async ({page}) => {
  await page.clock.install();
  await page.route("**/api.php?resource=settings", route => route.fulfill({json:{
    enabled:true,monitoring:false,sampleSeconds:60,organization:{},logging:false
  }}));
  const active = {...definition,hotplug:{agent:true}};
  await page.route("**/api.php?resource=vms", route => route.fulfill({json:[{
    uuid,name:"Quiet guest",state:"running",revision:"one",saved:active,active,capabilities:{}
  }]}));
  let count=0;
  await page.route("**/api.php?*resource=guest-details", route =>
    route.fulfill({json:{reported:["hostname"],hostname:"guest-read-"+(++count)}}));
  await page.reload();
  await page.getByRole("button",{name:"Quiet guest",exact:true}).click();
  await expect(page.getByText("guest-read-1")).toBeVisible();
  await page.clock.fastForward(300000);
  expect(count).toBe(1);
  await page.getByRole("button",{name:"Hardware",exact:true}).click();
  await page.locator(".avm-vm-rail").getByRole("button",{name:"Summary",exact:true}).click();
  await expect(page.getByText("guest-read-2")).toBeVisible();
});

test("RAM logs refresh only while their category is open", async ({page}) => {
  await page.clock.install();
  const writes:string[]=[];
  page.on("request", request => {if(request.method()==="POST") writes.push(request.url());});
  let count=0;
  await page.route("**/api.php?resource=logs", route => route.fulfill({json:{
    enabled:true,entries:[{at:"2026-11-16T10:00:00Z",data:{level:"warning",code:"TEST",message:"Log entry "+(++count)}}]
  }}));
  await page.getByRole("button",{name:"Settings",exact:true}).click();
  expect(count).toBe(0);
  const menu=page.getByRole("navigation",{name:"Settings sections"});
  await menu.getByRole("button",{name:"Logging & Diagnostics",exact:true}).click();
  await expect(page.getByText(/warning · TEST · Log entry 1/)).toBeVisible();
  await page.clock.fastForward(31000);
  await expect(page.getByText(/Log entry 2/)).toBeVisible();
  await menu.getByRole("button",{name:"General",exact:true}).click();
  await page.clock.fastForward(90000);
  expect(count).toBe(2);
  expect(writes).toEqual([]);
});

test("console menu offers native methods and closes the inline connection on navigation", async ({page})=>{
  await page.route("**/preview.html",r=>r.fulfill({contentType:"text/html",body:
    fs.readFileSync("tests/fixtures/preview.html","utf8").replace("catalog:{}","catalog:{},consoles:{browser:true,remote:true,rdp:true}")}));
  await page.route("**/api.php?resource=vms",r=>r.fulfill({json:[{
    uuid,name:"Console fixture",state:"running",revision:"one",active:{...definition,consoleProtocol:"spice",remoteProtocol:"spice"},
    saved:definition,capabilities:{},hasWebUI:true
  }]}));
  await page.route("**/api.php?resource=console&*",r=>r.fulfill({contentType:"text/html",body:"<h1>Native viewer fixture</h1>"}));
  await page.reload();
  await page.getByRole("button",{name:"Console fixture",exact:true}).click();
  const menu=page.locator("details.avm-console-menu");
  await menu.locator("summary").press("Enter");
  await expect(menu.getByRole("link",{name:"SPICE · New window"})).toHaveAttribute("target","_blank");
  for(const [name,view] of [["Remote Viewer (SPICE)","remote"],["Remote Desktop (RDP)","rdp"],["Guest WebUI","webui"]])
    await expect(menu.getByRole("link",{name,exact:true})).toHaveAttribute("href",new RegExp("view="+view+"$"));
  await page.route("**/api.php?resource=console&*view=rdp",r=>r.fulfill({status:409,json:{error:"No guest address available."}}));
  await menu.getByRole("link",{name:"Remote Desktop (RDP)",exact:true}).click();
  await expect(menu.getByRole("status")).toHaveText("No guest address available.");
  await page.route("**/api.php?resource=console&*view=remote",r=>r.fulfill({contentType:"application/octet-stream",body:"[virt-viewer]\ntype=spice\nport=5901\n"}));
  const download=page.waitForEvent("download");
  await menu.getByRole("link",{name:"Remote Viewer (SPICE)",exact:true}).click();
  expect((await download).suggestedFilename()).toBe(uuid+".vv");
  await menu.locator("summary").press("Enter");
  await menu.getByRole("button",{name:"SPICE · In this page"}).click();
  await expect(page.locator("nav.avm-vm-rail").getByRole("button",{name:"Console",exact:true})).toHaveAttribute("aria-current","page");
  await expect(page.frameLocator(".avm-inline-console iframe").getByRole("heading",{name:"Native viewer fixture"})).toBeVisible();
  await page.getByRole("button",{name:"Close console"}).click();
  await expect(page.locator(".avm-inline-console iframe")).toHaveCount(0);
  await expect(page.locator(".avm-vm-heading").getByTitle("Power state")).toHaveText("running");
});

test("VM information remains reviewed while start submits directly",async({page})=>{
  let change:any,submitted=0;
  await page.route("**/api.php*",async r=>{
    const req=r.request(),resource=new URL(req.url()).searchParams.get("resource");
    if(resource==="settings")return r.fulfill({json:{revision:"x",enabled:true,allowChanges:true,stateDirectory:"/mnt/cache/private",monitoring:false,sampleSeconds:60,organization:{}}});
    if(resource==="vms")return r.fulfill({json:[{uuid,name:"Power fixture",state:"shut off",revision:"one",saved:definition,capabilities:{}}]});
    if(req.method()==="POST"){
      const body=JSON.parse(new URLSearchParams(req.postData()!).get("payload")!);
      if(body.action==="plan"){
        change=body.change;
        return r.fulfill({json:{id:"plan-1",change,before:{from:"",to:change.value,state:"shut off"},expires:new Date(Date.now()+120000).toISOString()}});
      }
      if(body.action==="submit"){submitted++;return r.fulfill({json:{id:"job-1"}});}
    }
    return r.fallback();
  });
  await page.reload();
  await page.getByRole("button",{name:"Power fixture",exact:true}).click();
  await expect(page.getByRole("button",{name:"Start VM",exact:true})).toBeHidden();
  await expect(page.getByRole("button",{name:"Shut down",exact:true})).toHaveCount(0);
  await page.getByText("Edit VM information",{exact:true}).click();
  await page.getByLabel("VM description",{exact:true}).fill("Database test VM");
  const editor=page.locator(".avm-edit-info").filter({has:page.getByLabel("VM description",{exact:true})});
  await editor.getByRole("button",{name:"Review change"}).click();
  await expect(editor.getByText(/→ Database test VM/)).toBeVisible();
  expect(change.kind).toBe("vm.description");
  await page.getByLabel("VM description",{exact:true}).fill("Other");
  await expect(editor.getByRole("button",{name:"Save",exact:true})).toHaveCount(0);
  await page.getByText("Power",{exact:true}).click();
  await page.getByRole("button",{name:"Start VM",exact:true}).click();
  await expect.poll(()=>submitted).toBe(1);
  expect(change.kind).toBe("vm.start");
  await expect(page.getByRole("button",{name:"Confirm start",exact:true})).toHaveCount(0);
  await expect(page.locator("nav.avm-vm-rail").getByRole("button",{name:"Summary",exact:true})).toHaveAttribute("aria-current","page");
});

test("storage follows actual controller addresses and reviews a custom-size new disk",async({page})=>{
  const scsi={id:"scsi:1",bus:"scsi",model:"virtio-scsi",pci:"0000:00:08.0",free:["0:2:0"]};
  const pci={id:"pci:0",bus:"pci",model:"pci-root",free:["0000:00:09.0"]};
  const saved={...definition,controllers:[pci,scsi],storageTargets:{vd:["vdb"],sd:["sdb"]},diskSlots:pci.free,diskTargets:["vdb"],diskHotplugSlots:pci.free,
    disks:[{...definition.disks[0],target:"hdc",controller:pci.id,position:"0000:00:04.0"}],
    optical:[{target:"sda",bus:"scsi",controller:"scsi:1",position:"0:1:0",source:"",supported:true}]};
  let plan:any;
  await page.route("**/api.php*",async r=>{
    const req=r.request(),resource=new URL(req.url()).searchParams.get("resource");
    if(resource==="settings")return r.fulfill({json:{revision:"r",enabled:true,allowChanges:true,stateDirectory:"/mnt/cache/private",monitoring:false,sampleSeconds:60,organization:{}}});
    if(resource==="disk-pools")return r.fulfill({json:{"/mnt/cache":2048}});
    if(resource==="vms")return r.fulfill({json:[{uuid,name:"Hierarchy",state:"running",revision:"r",active:saved,saved,capabilities:{}}]});
    if(req.method()==="POST"){
      const body=JSON.parse(new URLSearchParams(req.postData()!).get("payload")!);
      if(body.action==="plan"){plan=body.change;return r.fulfill({json:{id:"review",change:plan,before:{},expires:new Date(Date.now()+30000).toISOString()}});}
    }
    return r.fallback();
  });
  await page.reload();await page.getByRole("button",{name:"Hierarchy",exact:true}).click();
  await page.getByRole("button",{name:"Disks",exact:true}).click();
  const nav=deviceMenu(page,"Storage");
  const disk=nav.locator('[data-section-key="disk:hdc"]');
  await expect(disk).toHaveClass(/avm-controller-child/);
  await expect(disk).toContainText("PCI 0000:00:04.0");
  await nav.locator('[data-section-key="controller:scsi:1"]').click();
  await expect(page.getByText("sda · Optical drive",{exact:false}).last()).toBeVisible();
  await page.getByText("Add a device to this controller",{exact:true}).click();
  await expect(page.getByLabel("Storage controller",{exact:true})).toHaveValue("scsi:1");
  await expect(page.getByLabel("Application mode",{exact:true}).locator("option")).toHaveCount(1);
  await nav.getByRole("button",{name:"Create virtual disk",exact:true}).click();
  await expect(page.getByLabel("Application mode",{exact:true})).toHaveValue("both");
  await page.getByLabel("Image directory",{exact:true}).fill("/mnt/cache/domains");
  await page.getByLabel("New filename",{exact:true}).fill("second.qcow2");
  const sizes=page.getByLabel("Virtual disk capacity",{exact:true});
  await expect(sizes.locator('option[value="4096"]')).toHaveCount(0);
  await sizes.selectOption("custom");
  await page.getByLabel("Virtual disk capacity · Unit",{exact:true}).selectOption("GiB");
  await page.getByLabel("Virtual disk capacity · Custom size",{exact:true}).fill("1.5");
  await page.getByRole("button",{name:"Review storage change"}).click();
  await expect(page.getByRole("button",{name:"Apply storage change"})).toBeVisible();
  expect(plan).toMatchObject({kind:"disk.create",mode:"both",capacityMiB:1536,value:"/mnt/cache/domains/second.qcow2",extra:"pci:0/0000:00:09.0",target:"vdb"});
  await page.getByLabel("Storage controller",{exact:true}).selectOption("scsi:1");
  await expect(page.getByRole("button",{name:"Apply storage change"})).toHaveCount(0);
  await expect(page.getByLabel("Application mode",{exact:true})).toHaveValue("config");
  await nav.getByRole("button",{name:"Add CD-ROM drive",exact:true}).click();
  await expect(page.getByLabel("Storage controller",{exact:true}).locator("option")).toHaveCount(1);
  await page.getByRole("button",{name:"Review storage change"}).click();
  expect(plan).toMatchObject({kind:"media.add",value:"",extra:"scsi:1/0:2:0"});
});

test("SATA disconnect review distinguishes current and saved devices and blocks a running port move", async ({ page }) => {
  const disk = {target: "sda", source: "/mnt/ssd-pool/data.qcow2", format:"qcow2", bus:"sata",controller:"sata:0",position:"0:0:1",readOnly:false,backing:false};
  const controller = {id:"sata:0",bus:"sata",free:["0:0:2"]};
  const before = {...definition, controllers:[controller], disks:[...definition.disks,disk]};
  let detached = false;
  let reviewedChange: any;
  let submitted = 0;
  await page.route("**/api.php*", async route => {
    const request = route.request();
    const resource = new URL(request.url()).searchParams.get("resource");
    if (resource === "settings") return route.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/ssd-pool/state",monitoring:false,sampleSeconds:60,organization:{}}});
    if (resource === "vms") return route.fulfill({json:[{uuid,name:"SATA fixture",state:"running",revision:"r",active:before,saved:detached?{...before,disks:definition.disks}:before,capabilities:{}}]});
    if (request.method() === "POST") {
      const body = JSON.parse(new URLSearchParams(request.postData()!).get("payload")!);
      if (resource === "disk-device") return route.fulfill({json:{available:true,change:body,reason:""}});
      if (body.action === "plan") {
        reviewedChange = body.change;
        return route.fulfill({json:{id:"p",change:body.change,before:{from:"sata:0/0:0:1"},expires:new Date(Date.now()+60000).toISOString()}});
      }
      if (body.action === "submit") {submitted++;return route.fulfill({json:{id:"task-fixture"}});}
    }
    return route.fallback();
  });
  const open = async () => {await openInventory(page);await page.getByRole("button",{name:"SATA fixture",exact:true}).click();};
  await open();
  await page.getByRole("button",{name:"Disks",exact:true}).click();
  await deviceMenu(page,"Storage").locator('[data-section-key="disk:sda"]').click();
  await openComponentSettings(page, "Disk connection");
  const panel = page.locator("section.avm-card").filter({has:page.getByRole("heading",{name:"Disk connection",exact:true})}).last();
  await expect(panel).toContainText("The disk image and its data are retained.");
  await panel.getByRole("button",{name:"Review storage change"}).click();
  await expect(panel.getByRole("button",{name:"Disconnect disk",exact:true})).toBeVisible();
  expect(reviewedChange).toMatchObject({kind:"disk.disconnect",vmId:uuid,value:disk.source,target:"sda",mode:"config"});
  await panel.getByLabel("Action",{exact:true}).selectOption("disk.replug");
  await expect(panel).toContainText("Fully stop the VM before moving a disk");
  await expect(panel.getByRole("button",{name:"Review storage change"})).toBeDisabled();
  expect(submitted).toBe(0);
  detached = true;
  await open();
  const pending = page.locator("section.avm-card").filter({has:page.getByRole("heading",{name:"Pending changes",exact:true})}).last();
  const row = pending.getByRole("row").filter({hasText:"sda"});
  await expect(row).toContainText(disk.source);
  await expect(row).toContainText("Absent");
});

test("the native-style ISO wizard requires a name and installation media before review", async ({page}) => {
  await page.route("**/api.php?resource=settings", route=>route.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/ssd-pool/ops",instanceDirectory:"/mnt/ssd-pool/domains",monitoring:false,sampleSeconds:60,organization:{}}}));
  await page.reload();
  await page.getByRole("button",{name:"Create VM from installation media",exact:true}).click();
  const review = page.getByRole("button",{name:"Review new VM",exact:true});
  await expect(review).toBeDisabled();
  await page.getByLabel("New VM name",{exact:true}).fill("Installer VM");
  await expect(review).toBeDisabled();
  await page.getByLabel("Installer ISO",{exact:true}).fill("/mnt/ssd-pool/installation.iso");
  await page.getByLabel("Guest type",{exact:true}).selectOption("windows11");
  await expect(page.getByLabel("Firmware",{exact:true})).toHaveValue("uefi-tpm");
  await expect(page.getByLabel("Startup memory",{exact:true})).toHaveValue("4096");
  await expect(page.getByLabel("System disk size",{exact:true})).toHaveValue("65536");
  await expect(review).toBeEnabled();
  await expect(page.getByRole("button",{name:"Create VM",exact:true})).toHaveCount(0);
});

test("a backup boot review targets the registered isolated copy of the selected set", async ({page})=>{
  const set = "a".repeat(32), stage = "b".repeat(32), recovered = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee";
  const repo = "/mnt/ssd-pool/backups", dest = "/mnt/ssd-pool/restores";
  const record = (id:string, kind:string, target:string, code:string) => ({id,code,state:"succeeded",updated:"2026-11-17T00:00:00Z",plan:{id,change:{vmId:uuid,kind,mode:"isolated-validation",target,value:""},before:{newVM:recovered,repository:repo,destination:dest}}});
  let change:any;
  await page.route("**/api.php*",async route=>{
    const req=route.request(),resource=new URL(req.url()).searchParams.get("resource");
    if (resource==="settings") return route.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/ssd-pool/ops",backupDirectory:repo,restoreDirectory:dest,monitoring:false,sampleSeconds:60,organization:{}}});
    if (resource==="backups") return route.fulfill({json:{configured:true,directory:repo,vmId:uuid,sets:[{id:set,status:"completed",mode:"stopped-full",vmName:"Home services",vmId:uuid,storedBytes:4096}]}});
    if (resource==="tasks") return route.fulfill({json:[record(stage,"restore.stage",set,"RESTORE_STAGED"),record("c".repeat(32),"restore.define",stage,"RESTORE_DEFINED")]});
    if (req.method()==="POST") {
      const body=JSON.parse(new URLSearchParams(req.postData()!).get("payload")!);expect(body.action).toBe("plan");
      change=body.change;return route.fulfill({json:{id:"review",change,expires:new Date(Date.now()+30000).toISOString(),before:{newVM:recovered,newName:"Isolated copy"}}});
    }
    return route.fallback();
  });
  await openInventory(page);await page.getByRole("button",{name:"Home services",exact:true}).click();
  await page.getByRole("navigation",{name:"VM sections"}).getByRole("button",{name:"VM backups"}).click();
  await page.getByText("Test restore",{exact:true}).click();
  await page.getByRole("button",{name:"Review boot test",exact:true}).click();
  await expect(page.getByRole("button",{name:"Start recovery VM and test boot"})).toBeVisible();
  expect(change).toMatchObject({kind:"restore.boot-test",target:stage,vmId:uuid,mode:"isolated-validation"});
});

test("VM Activity reads scoped journal pages and returns to the selected recent task", async ({page}) => {
  const job = (n: number) => ({
    id: n.toString(16).padStart(32,"0"), state: "succeeded", stage: "complete",
    message: "Journal entry " + n, plan: {change: {vmId: uuid, kind: "disk.grow"}},
  });
  const cursors: string[] = [];
  let failOlder = true;
  await page.route("**/api.php*", async r => {
    const q = new URL(r.request().url()).searchParams;
    if (q.get("resource") === "tasks") return r.fulfill({json: q.has("vmId") ? [job(90),job(89)] : []});
    if (q.get("resource") !== "task-history") return r.fallback();
    expect(r.request().method()).toBe("GET");
    expect(q.get("vmId")).toBe(uuid);
    cursors.push(q.get("before") || "");
    if (q.has("before") && failOlder) {
      failOlder = false;
      return r.fulfill({status:409,json:{error:"Operation pool offline"}});
    }
    return r.fulfill({json:q.has("before") ? {jobs:[job(1)]} : {jobs:[job(70),job(69)],nextBefore:"69"}});
  });
  await openInventory(page);
  await page.getByRole("button",{name:"Home services",exact:true}).click();
  await page.getByRole("navigation",{name:"VM sections"}).getByRole("button",{name:"Activity"}).click();
  const menu=page.getByRole("navigation",{name:"VM tasks"}), panel=page.getByRole("article");
  await expect(menu.getByRole("button")).toHaveCount(2);
  await menu.getByRole("button").nth(1).click();
  await expect(panel).toContainText("Journal entry 89");
  await page.getByRole("button",{name:"Browse task history"}).click();
  await expect(panel).toContainText("Journal entry 70");
  await expect(page.getByRole("button",{name:"Newer tasks"})).toBeDisabled();
  await page.getByRole("button",{name:"Older tasks"}).click();
  await expect(page.getByText("Operation pool offline",{exact:true})).toBeVisible();
  await expect(panel).toContainText("Journal entry 70");
  await page.getByRole("button",{name:"Older tasks"}).click();
  await expect(panel).toContainText("Journal entry 1");
  await expect(page.getByRole("button",{name:"Older tasks"})).toBeDisabled();
  await page.getByRole("button",{name:"Newer tasks"}).click();
  await expect(panel).toContainText("Journal entry 70");
  await page.getByRole("button",{name:"Back to recent tasks"}).click();
  await expect(panel).toContainText("Journal entry 89");
  expect(cursors).toEqual(["","69","69",""]);
});

test("central backups link an exact set both ways and keep backups from missing VMs accessible", async ({page}) => {
  const other = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee";
  const absent = "dddddddd-bbbb-cccc-dddd-eeeeeeeeeeee";
  const makeSet = (id: string, vmId: string, vmName: string, day: number) => ({
    id: id.repeat(32), vmId, vmName, created: new Date(Date.UTC(2026, 10, day)).toISOString(),
    mode: "stopped-full", status: "completed", consistency: "shutdown", storedBytes: 1024,
  });
  const first = makeSet("a", uuid, "Earlier name", 1);
  const newest = makeSet("b", uuid, "Duplicate name", 3);
  const foreign = makeSet("c", other, "Duplicate name", 2);
  const orphan = makeSet("d", absent, "Retired VM", 4);
  let sets = [foreign, first, orphan, newest];
  const reads: (string|null)[] = [], writes: string[] = [];
  await page.route("**/api.php*", async route => {
    const req = route.request(), query = new URL(req.url()).searchParams;
    if (req.method() === "POST") writes.push(req.postData() || "");
    if (query.get("resource") === "settings")
      return route.fulfill({json:{enabled:true, allowChanges:true, stateDirectory:"/mnt/test/state", backupDirectory:"/mnt/b/sets",
        restoreDirectory:"/mnt/test/recovery", organization:{}}});
    if (query.get("resource") === "vms")
      return route.fulfill({json: [uuid, other].map(id => ({uuid:id,name:"Duplicate name",state:"shut off",saved:definition,capabilities:{}}))});
    if (query.get("resource") === "backups") {
      const vmId = query.get("vmId");
      reads.push(vmId);
      return route.fulfill({json:{configured:true, directory:"/mnt/b/sets", vmId:vmId || undefined,
        sets:vmId ? sets.filter(s=>s.vmId === vmId) : sets}});
    }
    return route.fallback();
  });
  await page.reload();
  await page.getByRole("navigation",{name:"Advanced VM navigation"}).getByRole("button",{name:"Backup center"}).click();
  const picker = page.getByRole("combobox",{name:"Filter by VM"});
  const search = page.getByRole("searchbox",{name:"Search backup sets"});
  const article = page.getByRole("article");
  await expect(picker.locator('option').filter({hasText:uuid})).toHaveCount(1);
  await expect(picker.locator('option').filter({hasText:other})).toHaveCount(1);
  await search.fill("Earlier");
  await expect(article).toContainText(first.id);
  await search.fill("missing-name");
  await expect(page.getByText("No matching backup sets",{exact:true})).toBeVisible();
  await search.fill(first.id);
  expect(reads).toEqual([null]);
  const centralURL = page.url();
  expect(decodeURIComponent(centralURL)).toContain("#avm/backups/set:" + first.id);
  await article.getByRole("button",{name:"Open VM backups"}).click();
  await expect(article).toContainText(first.id);
  await expect(page).toHaveURL(url => decodeURIComponent(url.hash) === "#avm/vm/" + uuid + "/backups/set:" + first.id);
  const vmURL = page.url();
  const older = recoveryChoice(page,"Backup sets",/aaaaaaaa/);
  await expect(older).toHaveAttribute("aria-current","true");
  // Select a sibling set, then traverse each entry. UUID and full set ID determine the selection.
  await recoveryChoice(page,"Backup sets",/bbbbbbbb/).click();
  await expect(article).toContainText(newest.id);
  await page.goBack();
  await expect(older).toHaveAttribute("aria-current","true");
  expect(page.url()).toBe(vmURL);
  await page.goBack();
  await expect(article).toContainText(first.id);
  await expect(search).toHaveValue(first.id);
  await expect(article.getByRole("button",{name:"Open VM backups"})).toBeFocused();
  expect(page.url()).toBe(centralURL);
  await page.goForward();
  await expect(older).toHaveAttribute("aria-current","true");
  expect(page.url()).toBe(vmURL);
  await page.reload();
  await expect(older).toHaveAttribute("aria-current","true");
  await expect(recoveryChoice(page,"Backup sets",/cccccccc/)).toHaveCount(0);
  await page.getByRole("button",{name:"Open in backup management"}).click();
  await expect(picker).toHaveValue(uuid);
  await expect(article).toContainText(first.id);
  await expect(search).toHaveValue("");
  sets = sets.filter(s => s.id !== first.id);
  await article.getByRole("button",{name:"Open VM backups"}).click();
  await expect(page.getByRole("heading",{name:"Selected backup unavailable"})).toBeVisible();
  await expect(page.getByRole("button",{name:"Review integrity check"})).toHaveCount(0);
  await page.getByRole("button",{name:"Open in backup management"}).click();
  await picker.selectOption(absent);
  await expect(article).toContainText(orphan.id);
  await expect(article).toContainText("The source VM is unavailable");
  await expect(article.getByRole("button",{name:"Open VM backups"})).toHaveCount(0);
  await openComponentSettings(page, "Backup integrity check");
  await expect(article.getByRole("button",{name:"Review integrity check"})).toBeVisible();
  expect(reads).toEqual([null, uuid, uuid, null, uuid, uuid, null, uuid, null]);
  // A fresh link to a set owned by a different VM must never acquire that VM's actions.
  const mismatched = new URL(vmURL);
  mismatched.hash = mismatched.hash.replace(first.id, foreign.id);
  await page.goto(mismatched.href);
  await expect(page.getByRole("heading",{name:"Selected backup unavailable"})).toBeVisible();
  await expect(page.getByRole("button",{name:"Review integrity check"})).toHaveCount(0);
  expect(writes).toEqual([]);
});

test("central backup coverage and the VM share schedule, retention and manual backup review", async ({page}) => {
  const other = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee";
  const otherSchedule = {vmId:other, enabled:true, time:"23:00", timezone:"UTC", weekdays:[5]};
  let settings: any = {enabled:true,allowChanges:true,monitoring:false,organization:{},revision:"r1",
    stateDirectory:"/mnt/test/state",backupDirectory:"/mnt/backup/repo",retainBackups:{[other]:9},backupSchedules:[otherSchedule]};
  let saves = 0;
  const reviews: any[] = [];
  await page.route("**/api.php*", async route => {
    const req = route.request();
    if (req.method() === "POST") {
      const body = JSON.parse(new URLSearchParams(req.postData()!).get("payload")!);
      if (body.action === "settings.apply") {
        expect(body.revision).toBe(settings.revision);
        settings = {...body.settings, revision:"r"+(++saves+1)};
        return route.fulfill({json:{changed:true}});
      }
      expect(body.action).toBe("plan");
      reviews.push(body.change);
      return route.fulfill({json:{id:"preview",change:body.change,expires:new Date(Date.now()+30000).toISOString(),
        before:{disks:"1",bytes:"1024",repository:settings.backupDirectory}}});
    }
    const query = new URL(req.url()).searchParams;
    if (query.get("resource") === "vms") return route.fulfill({json:[
      {uuid,name:"Home services",state:"running",active:definition,saved:definition,capabilities:{}},
      {uuid:other,name:"Windows lab",state:"shut off",saved:definition,capabilities:{}},
    ]});
    if (query.get("resource") === "schedules") return route.fulfill({json:{initialized:true,
      states: [{vmId:other, next:"2026-11-20T23:00:00Z"}, {kind:"snapshot",vmId:other,next:"2040-01-01T00:00:00Z"}],
      runs: [
        {vmId:other,key:"schedule:snapshot:example",due:"2026-11-17T00:00:00Z",state:"skipped",reason:""},
        {vmId:other,key:"schedule:"+other+":2026-11-13",due:"2026-11-13T23:00:00Z",state:"submitted",reason:""},
      ]}});
    if (query.get("resource") === "backups") {
      const set = {id:"a".repeat(32),vmId:other,vmName:"Windows lab",created:"2026-11-13T23:15:00Z",
        status:"completed",mode:"stopped-full",consistency:"shutdown",storedBytes:2048};
      const vmId = query.get("vmId");
      return route.fulfill({json:{configured:true, directory:settings.backupDirectory, vmId:vmId || undefined,
        sets:!vmId || vmId === other ? [set] : []}});
    }
    if (new URL(req.url()).searchParams.get("resource") === "settings") return route.fulfill({json:settings});
    return route.fallback();
  });
  await page.reload();
  await page.getByRole("navigation",{name:"Advanced VM navigation"}).getByRole("button",{name:"Backup center"}).click();
  const table = page.getByRole("table");
  const row = table.getByRole("row").filter({hasText:"Home services"});
  await expect(row).toContainText("No completed backup");
  await expect(row).toContainText("Not configured");
  const otherRow = table.getByRole("row").filter({hasText:"Windows lab"});
  const nextRun = otherRow.getByRole("cell").nth(2);
  await expect(nextRun).toContainText("UTC");
  await expect(nextRun).toContainText("2026");
  await expect(nextRun).not.toContainText("2040");
  await expect(otherRow).toContainText("Submitted");
  await expect(otherRow).not.toContainText("Skipped");
  await page.locator("#avm-root").screenshot({path:"dist/central-backups.png"});
  await otherRow.getByRole("button").last().click();
  await expect(page.getByRole("article")).toContainText("a".repeat(32));
  await page.getByRole("combobox",{name:"Filter by VM"}).selectOption("");
  await row.getByRole("button",{name:"Home services"}).click();
  await page.getByLabel("Enable this backup schedule").check();
  await page.getByLabel("Backup time",{exact:true}).fill("02:15");
  await page.getByLabel("IANA timezone").fill("UTC");
  await page.getByRole("button",{name:"Save backup schedule"}).click();
  await expect.poll(()=>saves).toBe(1);
  await page.getByRole("button",{name:"Open VM backups"}).click();
  await expect(page.getByLabel("Backup time",{exact:true})).toHaveValue("02:15");
  await recoveryChoice(page,"Backup sets","VM backup policy").click();
  await page.getByLabel("Automatically remove older backups").check();
  await page.getByLabel("Successful backups to keep").fill("4");
  await page.getByRole("button",{name:"Save retention policy"}).click();
  await expect.poll(()=>saves).toBe(2);
  await page.getByRole("button",{name:"Open in backup management"}).click();
  await expect(page.getByLabel("Successful backups to keep")).toHaveValue("4");
  await recoveryChoice(page,"Backup sets","Create backup").click();
  await expect(page.getByText(/This running VM has no permission/)).toBeVisible();
  await page.getByRole("button",{name:"Review live backup"}).click();
  await expect(page.getByRole("button",{name:"Start live backup"})).toBeVisible();
  await page.getByRole("combobox",{name:"Filter by VM"}).selectOption(other);
  await expect(page.getByRole("button",{name:"Start live backup"})).toHaveCount(0);
  await recoveryChoice(page,"Backup sets","Create backup").click();
  await expect(page.getByRole("button",{name:"Review stopped VM backup"})).toBeEnabled();
  await page.getByRole("combobox",{name:"Filter by VM"}).selectOption("");
  await expect(row).toContainText("Daily · 02:15 · UTC");
  await page.setViewportSize({width:390,height:844});
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  expect(settings.backupSchedules).toContainEqual(otherSchedule);
  expect(settings.retainBackups).toEqual({[other]:9,[uuid]:4});
  expect(settings.backupShutdownSeconds).toBeUndefined();
  expect(reviews).toEqual([{kind:"backup.live",mode:"live-disks",vmId:uuid,target:"",value:"filesystem"}]);
});

test("coverage refreshes visible scheduler status independently of the backup repository", async ({page}) => {
  let schedules = 0, inventories = 0;
  await page.clock.install();
  await page.route("**/api.php*", async route => {
    const resource = new URL(route.request().url()).searchParams.get("resource");
    if (resource === "backups") {
      inventories++;
      return route.fulfill({status:503,json:{error:"Backup pool unavailable"}});
    }
    if (resource === "schedules") {
      schedules++;
      return route.fulfill({json:{initialized:true, states:[], runs:[
        {vmId:uuid,key:"schedule:"+uuid+":2026-11-16",due:"2026-11-16T07:00:00Z",state:schedules === 1 ? "claimed" : "skipped",reason:""},
      ]}});
    }
    return route.fallback();
  });
  await page.getByRole("navigation",{name:"Advanced VM navigation"}).getByRole("button",{name:"Backup center"}).click();
  const row = page.getByRole("row").filter({hasText:"Home services"});
  await expect(row).toContainText("Claimed");
  await expect(row.getByRole("cell").nth(4)).toHaveText("Unavailable");
  await expect(page.getByText("Backup pool unavailable")).toBeVisible();
  await page.clock.fastForward(61000);
  await expect(row).toContainText("Skipped");
  await page.getByText("Backup coverage",{exact:true}).click();
  const visibleReads = schedules;
  await page.clock.fastForward(180000);
  expect(schedules).toBe(visibleReads);
  expect(inventories).toBe(1);
});

test("shared backup scheduler preserves policies and links central edits to both VM views", async ({
  page,
}) => {
  const other = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee";
  const excluded = "cccccccc-bbbb-cccc-dddd-eeeeeeeeeeee";
  const isolated = {
    vmId: excluded,
    group: "Monthly guests",
    enabled: false,
    time: "08:15",
    timezone: "UTC",
    weekdays: [1],
  };
  const individual = {
    vmId: other,
    enabled: true,
    time: "23:00",
    timezone: "UTC",
    weekdays: [5],
  };
  let settings: any = {
    enabled: true,
    allowChanges: true,
    monitoring: false,
    organization: {},
    revision: "r1",
    stateDirectory: "/mnt/test/state",
    backupDirectory: "/mnt/backup/repo",
    retainBackups: { [other]: 9 },
    backupShutdownSeconds: { [other]: 120 },
    bitLockerVMs: { [other]: true },
    backupSchedules: [individual, isolated],
    snapshotSchedules: [{ ...individual, capture: "snapshot", keep: 4 }],
  };
  let writes = 0,
    rejectNext = false;
  await page.route("**/api.php*", async (route) => {
    const req = route.request();
    if (req.method() === "POST") {
      const params = new URLSearchParams(req.postData()!);
      expect(params.get("csrf_token")).toBe("fixture-token");
      const body = JSON.parse(params.get("payload")!);
      expect(body.action).toBe("settings.apply");
      expect(body.revision).toBe(settings.revision);
      if (rejectNext) {
        rejectNext = false;
        return route.fulfill({
          status: 409,
          json: { error: "settings changed; refresh before applying" },
        });
      }
      const changed =
        JSON.stringify(settings.backupSchedules) !==
        JSON.stringify(body.settings.backupSchedules);
      if (changed) writes++;
      settings = { ...body.settings, revision: "r" + (writes + 1) };
      return route.fulfill({ json: { changed } });
    }
    const res = new URL(req.url()).searchParams.get("resource");
    if (res === "settings") return route.fulfill({ json: settings });
    if (res === "vms")
      return route.fulfill({
        json: [
          {
            uuid,
            name: "Home services",
            state: "running",
            active: definition,
            saved: definition,
            backupProfile: {full:true, live:true, incremental:false, liveVM:true},
            capabilities: {},
          },
          {
            uuid: other,
            name: "Windows lab",
            state: "shut off",
            saved: {...definition, tpm:true},
            backupProfile: {full:true, live:true, incremental:true, liveVM:false},
            capabilities: {},
          },
          {
            uuid: excluded,
            name: "Build server",
            state: "shut off",
            saved: definition,
            capabilities: {},
          },
        ],
      });
    return route.fallback();
  });
  await page.reload();
  const btn = (name: string) => page.getByRole("button", { name, exact: true });
  await page
    .getByRole("navigation", { name: "Advanced VM navigation" })
    .getByRole("button", { name: "Backup center" })
    .click();
  await btn("Backup scheduler").click();
  await expect(
    page.getByRole("checkbox", { name: "Build server" }),
  ).toBeDisabled();
  const coverage = page.getByRole("region", { name: "Planned recovery options" });
  const mode = page.getByLabel("Scheduled capture mode");
  const windows = page.getByRole("checkbox", { name: "Windows lab" });
  const home = page.getByRole("checkbox", { name: "Home services" });
  await expect(coverage).toContainText("Select a VM");
  await mode.selectOption("incremental-crash");
  await windows.check();
  await expect(coverage).toContainText("unlock it read-only in Windows");
  await expect(coverage).toContainText("Requires a stopped full backup");
  await home.check();
  await expect(coverage).toContainText("standalone QCOW2");
  await expect(coverage.getByRole("button")).toHaveCount(0);
  await home.uncheck();
  await btn("Use stopped full backup").click();
  await expect(mode).toHaveValue("");
  await expect(coverage).toContainText("Original UUID recovery requires registration checks");
  expect(writes).toBe(0);
  await windows.uncheck();
  await page.getByLabel("Schedule name").fill("Nightly guests");
  await page.getByLabel("IANA timezone").fill("UTC");
  await page.getByLabel("Backup time", { exact: true }).fill("02:15");
  await page.getByLabel("Enable this backup schedule").check();
  await page.getByRole("checkbox", { name: "Home services" }).check();
  await expect(
    page.getByText(/Running VMs without shutdown permission/),
  ).toContainText("Home services");
  await page.getByRole("checkbox", { name: "Windows lab" }).check();
  await expect(btn("Save shared schedule")).toBeDisabled();
  await page
    .getByLabel("Replace the individual schedules for the selected VMs")
    .check();
  rejectNext = true;
  await btn("Save shared schedule").click();
  await expect(
    page.getByRole("status").filter({ hasText: "refresh before applying" }),
  ).toBeVisible();
  await expect(
    page.getByRole("checkbox", { name: "Windows lab" }),
  ).toBeChecked();
  await btn("Save shared schedule").click();
  await expect(
    page.getByRole("heading", { name: "Shared backup schedule" }),
  ).toBeVisible();
  await expect(btn("Open VM schedule")).toHaveCount(2);
  const groupId = settings.backupSchedules.find((s: any) => s.vmId === uuid).groupId;
  expect(groupId).toMatch(/^shared:[0-9a-f]{32}$/);
  expect(settings.backupSchedules.find((s: any) => s.vmId === other).groupId).toBe(groupId);
  const centralRoute = page.url();
  expect(decodeURIComponent(new URL(centralRoute).hash)).toBe("#avm/backups/scheduler:" + groupId);
  const before = structuredClone(settings.backupSchedules);
  await btn("Save shared schedule").click();
  await expect(
    page.getByText("No changes to save", { exact: true }),
  ).toBeVisible();
  expect(settings.backupSchedules).toEqual(before);
  expect(writes).toBe(1);
  await page
    .locator("#avm-root")
    .screenshot({ path: "dist/shared-backup-scheduler.png" });
  for (const [name, id] of [["Home services", uuid], ["Windows lab", other]]) {
    await page
      .locator(".avm-schedule-member")
      .filter({ hasText: name })
      .getByRole("button", { name: "Open VM schedule" })
      .click();
    await expect(
      page.getByRole("heading", { name: "Nightly guests" }),
    ).toBeVisible();
    const vmHash = "#avm/vm/" + id + "/backups/schedule:" + groupId;
    await expect.poll(() => decodeURIComponent(new URL(page.url()).hash)).toBe(vmHash);
    const vmRoute = page.url();
    await page.goBack();
    await expect(page.getByLabel("Schedule name")).toHaveValue("Nightly guests");
    await expect(page).toHaveURL(centralRoute);
    await expect(page.locator(".avm-schedule-member").filter({hasText:name}).getByRole("button")).toBeFocused();
    await page.goForward();
    await expect(page).toHaveURL(vmRoute);
    await expect(page.getByRole("heading", {name:"Nightly guests",exact:true})).toBeVisible();
    await expect(page.getByText(/Selected VMs · /)).toContainText(
      "Windows lab",
    );
    await expect(page.getByText(/Selected VMs · /)).toContainText(
      "Home services",
    );
    await page
      .getByRole("navigation", { name: "VM sections" })
      .getByRole("button", { name: "Automation" })
      .click();
    await expect(
      page.getByRole("heading", { name: "Nightly guests" }),
    ).toBeVisible();
    await btn("Open shared schedule").click();
    await expect(page.getByLabel("Schedule name")).toHaveValue(
      "Nightly guests",
    );
  }
  await page.getByLabel("Schedule name").fill("Weekend pair");
  await page.getByLabel("Backup time", { exact: true }).fill("06:10");
  await btn("Save shared schedule").click();
  await expect(
    page.getByRole("navigation", { name: "Backup schedules" }),
  ).toContainText("Weekend pair");
  await expect(page).toHaveURL(centralRoute);
  await page.goBack();
  await expect(page.getByRole("heading", {name:"Weekend pair",exact:true})).toBeVisible();
  await page.goForward();
  await expect(page.getByLabel("Schedule name")).toHaveValue("Weekend pair");
  await page.reload();
  await expect(page.getByLabel("Backup time",{exact:true})).toHaveValue("06:10");
  await btn("Back to backup management").click();
  const rows = page.getByRole("table").getByRole("row");
  await expect(rows.filter({ hasText: "Home services" })).toContainText(
    "Weekend pair",
  );
  await expect(rows.filter({ hasText: "Windows lab" })).toContainText("06:10");
  await btn("Backup scheduler").click();
  await page
    .getByRole("navigation", { name: "Backup schedules" })
    .getByRole("button", { name: /Weekend pair/ })
    .click();
  await page.setViewportSize({ width: 390, height: 844 });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
  await page.getByRole("checkbox", { name: "Home services" }).uncheck();
  await btn("Save shared schedule").click();
  await expect(btn("Open VM schedule")).toHaveCount(1);
  expect(
    settings.backupSchedules.find((s: any) => s.vmId === uuid),
  ).toBeUndefined();
  await btn("Remove shared schedule").click();
  await btn("Cancel").click();
  await expect(btn("Confirm removal")).toHaveCount(0);
  await btn("Remove shared schedule").click();
  await btn("Confirm removal").click();
  await expect(page.getByLabel("Schedule name")).toHaveValue("");
  expect(settings.backupSchedules).toEqual([isolated]);
  expect(settings.backupShutdownSeconds).toEqual({ [other]: 120 });
  expect(settings.retainBackups).toEqual({ [other]: 9 });
  expect(settings.snapshotSchedules).toEqual([
    { ...individual, capture: "snapshot", keep: 4 },
  ]);
});

test("editing a shared schedule keeps unavailable members and distinguishes duplicate VM names", async ({
  page,
}) => {
  const twin = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee";
  const missing = "cccccccc-bbbb-cccc-dddd-eeeeeeeeeeee";
  const group = {
    group: "Archive guests",
    enabled: false,
    time: "04:10",
    timezone: "UTC",
    weekdays: [6],
  };
  let settings: any = {
    revision: "before",
    enabled: true,
    allowChanges: true,
    organization: {},
    stateDirectory: "/mnt/test/state",
    backupSchedules: [
      { ...group, vmId: uuid },
      { ...group, vmId: missing },
    ],
  };
  await page.route("**/api.php*", async (route) => {
    const req = route.request();
    if (req.method() === "POST") {
      const payload = JSON.parse(
        new URLSearchParams(req.postData()!).get("payload")!,
      );
      expect(payload.action).toBe("settings.apply");
      settings = { ...payload.settings, revision: "after" };
      return route.fulfill({ json: { changed: true } });
    }
    const resource = new URL(req.url()).searchParams.get("resource");
    if (resource === "settings") return route.fulfill({ json: settings });
    if (resource === "vms")
      return route.fulfill({
        json: [uuid, twin].map((id) => ({
          uuid: id,
          name: "Worker",
          state: "shut off",
          saved: definition,
          capabilities: {},
        })),
      });
    return route.fallback();
  });
  await page.reload();
  await page
    .getByRole("navigation", { name: "Advanced VM navigation" })
    .getByRole("button", { name: "Backup center" })
    .click();
  await page
    .getByRole("button", { name: "Backup scheduler", exact: true })
    .click();
  await page
    .getByRole("navigation", { name: "Backup schedules" })
    .getByRole("button", { name: /Archive guests/ })
    .click();
  await expect(
    page.getByRole("checkbox", { name: "Worker · " + uuid, exact: true }),
  ).toBeChecked();
  const other = page.getByRole("checkbox", {
    name: "Worker · " + twin,
    exact: true,
  });
  await expect(other).not.toBeChecked();
  const absent = page
    .locator(".avm-schedule-member")
    .filter({ hasText: missing });
  await expect(absent.getByRole("checkbox")).toBeChecked();
  await expect(absent).toContainText("VM unavailable");
  await expect(absent.getByRole("button")).toHaveCount(0);
  await other.check();
  await page.getByRole("button", { name: "Save shared schedule" }).click();
  await expect
    .poll(() => settings.backupSchedules.map((s: any) => s.vmId))
    .toEqual([uuid, missing, twin]);
});

test("central pools, bridges and VLANs open the matching VM device", async ({
  page,
}) => {
  const fixture = JSON.parse(
    fs.readFileSync(
      "tests/fixtures/unraid-7.3.4/resource-overview.json",
      "utf8",
    ),
  );
  const lab = process.env.AVM_RESOURCE_FIXTURE_DIR;
  const report = lab
    ? JSON.parse(fs.readFileSync(lab + "/resources.json", "utf8"))
    : fixture.resources;
  const vmList = lab
    ? JSON.parse(fs.readFileSync(lab + "/vms.json", "utf8"))
    : fixture.vms;
  let reads = 0,
    fail = false,
    dropVM = false;
  await page.route("**/api.php*", async (route) => {
    const req = route.request();
    expect(req.method()).toBe("GET");
    const res = new URL(req.url()).searchParams.get("resource");
    if (res === "resource-overview") {
      reads++;
      if (fail)
        return route.fulfill({
          status: 503,
          json: { error: "Inventory temporarily unavailable" },
        });
      return route.fulfill({ json: report });
    }
    if (res === "vms") return route.fulfill({ json: dropVM ? [] : vmList });
    return route.fallback();
  });
  await page.reload();
  const b = (name: string) => page.getByRole("button", { name, exact: true });
  await b("Resources").click();
  const menu = page.getByRole("navigation", {
    name: "Pools and network interfaces",
  });
  const pick = async (name: string) =>
    menu.getByRole("button", { name: new RegExp("^" + name + " ") }).click();
  const detail = page.locator(".avm-resource-detail");
  const device = page.locator(".avm-section-choice[aria-current=true]");
  await pick("/mnt/data-pool");
  await expect(
    detail.getByRole("heading", { name: "resource-alpha" }),
  ).toBeVisible();
  await expect(
    detail.getByRole("heading", { name: "resource-beta" }),
  ).toBeVisible();
  await expect(
    detail.getByText("/mnt/data-pool/domains/next.raw", { exact: true }),
  ).toBeVisible();
  await expect(detail.getByText("Free space", { exact: false })).toBeVisible();
  await page
    .locator("#avm-root")
    .screenshot({ path: "dist/resource-overview-pool.png" });
  await detail.getByRole("button", { name: "Backing image · sda" }).click();
  await expect(device).toContainText("sda");
  await expect(
    page.getByRole("heading", { name: "resource-alpha", exact: true }),
  ).toBeVisible();
  await b("Back to storage and network").click();
  await expect(
    menu.getByRole("button", { name: /^\/mnt\/data-pool / }),
  ).toHaveAttribute("aria-current", "true");
  await pick("VLAN 23 · br-two");
  await expect(detail.getByText("Saved only")).toBeVisible();
  await pick("VLAN 23 · br-one");
  await expect(detail.getByText("Active only")).toBeVisible();
  await page
    .locator("#avm-root")
    .screenshot({ path: "dist/resource-overview-vlan.png" });
  await detail
    .getByRole("button", { name: "Network adapter · 52:54:00:97:00:01" })
    .click();
  await expect(device).toContainText("52:54:00:97:00:01");
  await b("Back to storage and network").click();
  await pick("br-vlan");
  await expect(
    detail.getByRole("heading", { name: "resource-beta" }),
  ).toBeVisible();
  await pick("br-idle");
  await expect(
    detail.getByText("No VM devices reference this resource."),
  ).toBeVisible();
  fail = true;
  await b("Refresh inventory").click();
  await expect(
    page.getByText(/Host resource inventory unavailable/),
  ).toBeVisible();
  await expect(menu).toHaveCount(0);
  fail = false;
  await b("Refresh inventory").click();
  await pick("VLAN 77 · bond0");
  dropVM = true;
  await detail.getByRole("button", { name: /Network adapter/ }).click();
  await expect(
    page.getByRole("status").filter({ hasText: "VM unavailable" }),
  ).toBeVisible();
  await expect(menu).toBeVisible();
  expect(reads).toBe(5);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
});

test("bond and macvtap resources open the correct VM adapter and retain selection", async ({
  page,
}) => {
  const lab = process.env.AVM_MACVTAP_FIXTURE_DIR;
  const fixture = JSON.parse(
    fs.readFileSync(
      "tests/fixtures/unraid-7.3.4/macvtap-overview.json",
      "utf8",
    ),
  );
  const report = lab
    ? JSON.parse(fs.readFileSync(lab + "/resources.json", "utf8"))
    : fixture.resources;
  const vmList = lab
    ? JSON.parse(fs.readFileSync(lab + "/vms.json", "utf8"))
    : fixture.vms;
  await page.route("**/api.php*", async (route) => {
    expect(route.request().method()).toBe("GET");
    const resource = new URL(route.request().url()).searchParams.get(
      "resource",
    );
    if (resource === "resource-overview")
      return route.fulfill({ json: report });
    if (resource === "vms") return route.fulfill({ json: vmList });
    return route.fallback();
  });
  await page.reload();
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true });
  await button("Resources").click();
  const menu = page.getByRole("navigation", {
    name: "Pools and network interfaces",
  });
  const detail = page.locator(".avm-resource-detail");
  await menu
    .getByRole("button", { name: "bond0 Network bond · VMs · 2", exact: true })
    .click();
  await expect(
    detail.getByRole("heading", { name: "macvtap-alpha" }),
  ).toBeVisible();
  await expect(
    detail.getByRole("heading", { name: "macvtap-beta" }),
  ).toBeVisible();
  await expect(
    detail.getByRole("button", { name: /Network adapter/ }),
  ).toHaveCount(4);
  await expect(detail.getByText("Active only", { exact: true })).toHaveCount(1);
  await expect(
    detail.getByText("Active and saved", { exact: true }),
  ).toHaveCount(2);
  await expect(detail.getByText("Saved only", { exact: true })).toHaveCount(1);
  await page
    .locator("#avm-root")
    .screenshot({ path: "dist/resource-overview-bond.png" });
  await menu
    .getByRole("button", { name: "bond1 Network bond · VMs · 1", exact: true })
    .click();
  await detail
    .getByRole("button", {
      name: "Network adapter · 52:54:00:97:00:01",
      exact: true,
    })
    .click();
  await expect(
    page.getByRole("heading", { name: "macvtap-alpha", exact: true }),
  ).toBeVisible();
  await expect(
    page
      .getByRole("navigation", { name: "Network adapters" })
      .locator("[aria-current=true]"),
  ).toContainText("52:54:00:97:00:01");
  await button("Back to storage and network").click();
  await expect(
    menu.getByRole("button", {
      name: "bond1 Network bond · VMs · 1",
      exact: true,
    }),
  ).toHaveAttribute("aria-current", "true");
  const port = report.resources.find(
    (r: any) =>
      r.kind === "macvtap" &&
      r.uses.some((u: any) => u.device === "52:54:00:97:00:02" && u.live),
  );
  expect(port.parent).toBe("bond0.77");
  const portLabel = port.name + " Macvtap · VMs · 1";
  await menu.getByRole("button", { name: portLabel, exact: true }).click();
  await expect(
    detail.getByText("Underlying interface · bond0.77", { exact: true }),
  ).toBeVisible();
  await expect(detail.getByText("Active only", { exact: true })).toBeVisible();
  await page
    .locator("#avm-root")
    .screenshot({ path: "dist/resource-overview-macvtap.png" });
  await detail
    .getByRole("button", {
      name: "Network adapter · 52:54:00:97:00:02",
      exact: true,
    })
    .click();
  await expect(
    page
      .getByRole("navigation", { name: "Network adapters" })
      .locator("[aria-current=true]"),
  ).toContainText("52:54:00:97:00:02");
  await button("Back to storage and network").click();
  await expect(
    menu.getByRole("button", { name: portLabel, exact: true }),
  ).toHaveAttribute("aria-current", "true");
  await menu
    .getByRole("button", { name: "vhost0.77 Macvtap · VMs · 1", exact: true })
    .click();
  await expect(detail.getByText("Saved only", { exact: true })).toBeVisible();
  await expect(
    detail.getByText("Macvtap mode · private", { exact: true }),
  ).toBeVisible();
  await menu
    .getByRole("button", {
      name: "VLAN 77 · bond0 VLAN · VMs · 1",
      exact: true,
    })
    .click();
  await expect(
    detail.getByRole("button", { name: /Network adapter/ }),
  ).toHaveCount(2);
  await menu
    .getByRole("button", { name: /^Other or unresolved networks/ })
    .click();
  await expect(detail.getByText("missing0", { exact: true })).toBeVisible();
  await expect(
    detail.getByRole("button", { name: /Network adapter/ }),
  ).toHaveCount(1);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
});

test("external copy review and recorded outcome are shared by central and VM backups", async ({page}) => {
  const set = {id:"a".repeat(32),vmId:uuid,vmName:"Linux test",created:"2026-11-17T12:00:00Z",mode:"stopped-full",status:"completed",storedBytes:128};
  const changes:any[]=[];
  await page.route("**/api.php*",async route=>{
    const req=route.request(),q=new URL(req.url()).searchParams;
    if(req.method()==="POST") {
      const body=JSON.parse(new URLSearchParams(req.postData()||"").get("payload")||"{}");
      if(body.action==="plan") {changes.push(body.change);return route.fulfill({json:{id:"copy-plan",expires:new Date(Date.now()+120000).toISOString(),change:body.change,before:{destination:"/mnt/remote/backup-copies"}}});}
      if(body.action==="submit")return route.fulfill({json:{id:"copy-job"}});
    }
    if(q.get("resource")==="settings")return route.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/test/state",backupDirectory:"/mnt/b/sets",organization:{},hosts:[{label:"Recovery server",address:"recovery.test",port:22,hostKey:"fixture"}]}});
    if(q.get("resource")==="backups")return route.fulfill({json:{configured:true,directory:"/mnt/b/sets",vmId:q.get("vmId") || undefined,sets:[set]}});
    if(q.get("resource")==="tasks")return route.fulfill({json:[{id:"old-copy",state:"succeeded",updated:"2026-11-17T13:00:00Z",plan:{before:{repository:"/mnt/b/sets"},change:{kind:"backup.copy",target:set.id,vmId:uuid,value:"Recovery server"}}}]});
    return route.fallback();
  });
  await page.reload();
  await page.getByRole("navigation",{name:"Advanced VM navigation"}).getByRole("button",{name:"Backup center"}).click();
  await openComponentSettings(page, "External backup copies");
  const panel=page.locator("section.avm-card").filter({has:page.getByRole("heading",{name:"External backup copies",exact:true})});
  await expect(panel).toContainText("Verified at completion");
  await expect(panel.getByRole("combobox",{name:"Backup destination host"})).toHaveValue("Recovery server");
  await panel.getByRole("button",{name:"Review external copy"}).click();
  await expect(panel).toContainText("/mnt/remote/backup-copies");
  await expect(panel.getByRole("button",{name:"Copy backup",exact:true})).toBeVisible();
  expect(changes).toEqual([{kind:"backup.copy",mode:"remote",vmId:uuid,target:set.id,value:"Recovery server"}]);
  await page.getByRole("button",{name:"Open VM backups"}).click();
  await openComponentSettings(page, "External backup copies");
  await expect(panel).toContainText("Verified at completion");
  await expect(panel.getByRole("button",{name:"Review external copy"})).toBeEnabled();
  await page.getByRole("button",{name:"Open in backup management"}).click();
  await openComponentSettings(page, "External backup copies");
  await expect(panel).toContainText("Verified at completion");
  await page.screenshot({path:"test-results/external-backup-copies.png",fullPage:true});
});

test("external destination settings keep secrets separate and use the native NAS field", async ({
  page,
}) => {
  const id = "cccccccccccccccccccccccccccccccc",
    secret = "only-in-explicit-secret-request",
    sent: any[] = [];
  const target = {
    id,
    name: "Cloud archive",
    kind: "s3",
    endpoint: "https://s3.example.test",
    region: "us-east-1",
    bucket: "vm-backups",
    prefix: "avm",
    serverEncryption: true,
  };
  let settings: any = {
    revision: "external-settings",
    sampleSeconds: 60,
    enabled: true,
    allowChanges: true,
    stateDirectory: "/mnt/pool/state",
    backupDirectory: "/mnt/pool/backups",
    organization: {},
    monitoring: false,
    logging: false,
    history: false,
    backupTargets: [target],
  };
  await page.addInitScript(() => Object.defineProperty(crypto, "randomUUID", {value:undefined}));
  await mockHostPathPicker(page);
  await page.route("**/api.php*", async (route) => {
    const req = route.request(),
      q = new URL(req.url()).searchParams;
    if(q.get("resource")==="cloud-retention"){
      expect(req.method()).toBe("GET");expect(q.get("targetId")).toBe(id);
      expect(q.get("keep")).toBe("2");
      return route.fulfill({json:{destination:id,keep:2,candidates:1,candidateBytes:1024,rows:[
        {id:"b".repeat(32),name:"Fixture VM",bytes:1024,decision:"candidate",reason:"Older than the retained copies."},
        {id:"a".repeat(32),name:"Fixture VM",bytes:2048,decision:"protected",reason:"Held for local recovery."}
      ]}});
    }
    if (req.method() === "POST") {
      const body = JSON.parse(
        new URLSearchParams(req.postData()!).get("payload")!,
      );
      sent.push(body);
      if (body.action === "settings.apply") {
        expect(JSON.stringify(body)).not.toContain(secret);
        settings = { ...body.settings, revision: "saved" };
        return route.fulfill({ json: { changed: true } });
      }
      if (body.action === "backup-target.credentials")
        return route.fulfill({ json: { saved: true } });
    }
    if (q.get("resource") === "settings")
      return route.fulfill({ json: settings });
    if (q.get("resource") === "backup-targets") {
      await new Promise((r) => setTimeout(r, 500));
      return route.fulfill({
        json: [{ id, revision: "target-rev", credentialsConfigured: false }],
      });
    }
    return route.fallback();
  });
  await page.reload();
  await page
    .getByRole("navigation", { name: "Advanced VM navigation" })
    .getByRole("button", { name: "Settings", exact: true })
    .click();
  await page
    .getByRole("button", { name: /^External backup destinations/ })
    .click();
  await expect(
    page.getByRole("button", { name: "Apply changes", exact: true }),
  ).toBeDisabled();
  await expect(page.getByLabel("Bandwidth limit (KiB/s)",{exact:true})).toHaveValue("0");
  await page.getByLabel("Bandwidth limit (KiB/s)",{exact:true}).fill("2048");
  await page.getByLabel("Use a daily bandwidth window").check();
  await page.getByLabel("Window start",{exact:true}).fill("22:00");
  await page.getByLabel("Window end",{exact:true}).fill("06:00");
  await page.getByLabel("Window timezone").fill("Europe/Amsterdam");
  await page.getByLabel("Window limit (KiB/s)").fill("0");
  const keep=page.getByLabel("Copies to keep per VM"),auto=page.getByLabel("Automatically clean up after a verified copy");
  await expect(keep).toHaveValue("0");await expect(auto).toBeDisabled();
  await keep.fill("2");await page.getByRole("button",{name:"Preview retention"}).click();
  await expect(page.getByRole("row").filter({hasText:"Older than the retained copies."})).toContainText("1 KiB");
  await expect(page.getByRole("row").filter({hasText:"Held for local recovery."})).toContainText("Protected");
  expect(sent).toHaveLength(0);
  await auto.check();await expect(page.getByRole("row").filter({hasText:"Older than the retained copies."})).toHaveCount(0);
  await page.getByText("S3 credentials", { exact: true }).click();
  await page.getByLabel("Access key ID", { exact: true }).fill("test-access");
  await page.getByLabel("Secret access key", { exact: true }).fill(secret);
  await expect(
    page.getByRole("button", { name: "Save S3 credentials", exact: true }),
  ).toBeEnabled();
  await expect(
    page.getByLabel("Secret access key", { exact: true }),
  ).toHaveValue(secret);
  await page
    .getByRole("button", { name: "Save S3 credentials", exact: true })
    .click();
  await expect(
    page.getByLabel("Secret access key", { exact: true }),
  ).toHaveValue("");
  expect(sent).toEqual([
    {
      action: "backup-target.credentials",
      targetId: id,
      credentials: {
        accessKey: "test-access",
        secretKey: secret,
        sessionToken: "",
        targetRevision: "target-rev",
      },
    },
  ]);
  await page.getByText("Client-side encryption",{exact:true}).click();
  const downloadEvent = page.waitForEvent("download");
  await page.getByRole("button", {name:"Generate and download recovery key"}).click();
  const download = await downloadEvent;
  const recoveryFile = JSON.parse(fs.readFileSync((await download.path())!, "utf8"));
  const recoveryKey = recoveryFile.keyHex;
  expect(recoveryKey).toMatch(/^[a-f0-9]{64}$/);
  expect(recoveryFile).toEqual({format:"unraid-advanced-vm/s3-recovery", version:1,
    keyHex:recoveryKey, fingerprint:expect.stringMatching(/^[a-f0-9]{64}$/),
    destination:{endpoint:target.endpoint,region:target.region,bucket:target.bucket,prefix:target.prefix}});
  expect(download.suggestedFilename()).toContain(recoveryFile.fingerprint.slice(0,12));
  await expect(page.getByText(/^Key fingerprint [a-f0-9]{64}$/)).toBeVisible();
  await page
    .getByLabel("S3 endpoint", { exact: true })
    .fill("https://changed.example.test");
  await expect(
    page.getByRole("button", { name: "Save S3 credentials", exact: true }),
  ).toBeDisabled();
  await page
    .getByRole("button", { name: "Add backup destination", exact: true })
    .click();
  await page
    .getByLabel("Destination name", { exact: true })
    .last()
    .fill("NAS archive");
  await page.getByLabel("NAS backup directory", { exact: true }).click();
  await page
    .getByRole("button", { name: "/mnt/fast/VM files/", exact: true })
    .click();
  await expect(
    page.getByLabel("NAS backup directory", { exact: true }),
  ).toHaveValue("/mnt/fast/VM files");
  await page
    .getByLabel("NAS backup directory", { exact: true })
    .fill("/mnt/remotes/nas/backup");
  await page
    .getByRole("button", { name: "Apply changes", exact: true })
    .click();
  await expect
    .poll(() => sent.filter((x) => x.action === "settings.apply").length)
    .toBe(1);
  expect(JSON.stringify(sent[1])).not.toContain(recoveryKey);
  expect(sent[1].settings.backupTargets[0].clientKeyId).toMatch(/^[a-f0-9]{64}$/);
  expect(sent[1].settings.backupTargets[0]).toMatchObject({keepCopies:2,autoPrune:true});
  expect(sent[1].settings.backupTargets[0].bandwidth).toEqual({kibPerSecond:2048,
    window:{start:"22:00",end:"06:00",timezone:"Europe/Amsterdam",kibPerSecond:0}});
  expect(sent[1].settings.backupTargets[1].path).toBe(
    "/mnt/remotes/nas/backup",
  );
  await page.evaluate(() => window.scrollTo(0, 0));
  await page.screenshot({
    path: "test-results/external-backup-destinations.png",
    fullPage: true,
  });
  const credentials = page.locator("details").filter({has:page.locator("summary", {hasText:/^S3 credentials$/})}).last();
  await credentials.locator("summary").click();
  await credentials.getByLabel("Access key ID",{exact:true}).fill("test-access");
  await credentials.getByLabel("Secret access key",{exact:true}).fill(secret);
  const file = credentials.getByLabel("Load recovery file");
  const load = (contents: unknown) => file.setInputFiles({name:"restore.json", mimeType:"application/json",buffer:Buffer.from(JSON.stringify(contents))});
  await load(recoveryFile);
  await expect(credentials.getByText("This recovery file belongs to a different S3 destination.")).toBeVisible();
  await expect(credentials.getByLabel("Recovery key (hex)")).toHaveValue("");
  await load({...recoveryFile, fingerprint:"0".repeat(64)});
  await expect(credentials.getByText("The recovery file fingerprint does not match its key.")).toBeVisible();
  await file.setInputFiles({name:"legacy.key",mimeType:"text/plain",buffer:Buffer.from(recoveryKey+"\n")});
  await expect(credentials.getByLabel("Recovery key (hex)")).toHaveValue(recoveryKey);
  await page.getByLabel("S3 endpoint", {exact:true}).fill(target.endpoint);
  await page.getByRole("button", {name:"Apply changes",exact:true}).click();
  const restored = page.locator("details").filter({has:page.locator("summary",{hasText:/^S3 credentials$/})}).last();
  await restored.locator("summary").click();
  await restored.getByLabel("Access key ID",{exact:true}).fill("test-access");
  await restored.getByLabel("Secret access key",{exact:true}).fill(secret);
  await restored.getByLabel("Load recovery file").setInputFiles({name:download.suggestedFilename(),mimeType:"application/json",buffer:Buffer.from(JSON.stringify(recoveryFile))});
  await expect(restored.getByText("Recovery file loaded for this destination.")).toBeVisible();
  expect(sent.filter(body => body.action === "settings.apply").every(body => !JSON.stringify(body).includes(recoveryKey))).toBeTruthy();
  await credentials.getByRole("button",{name:"Save S3 credentials"}).click();
  await expect.poll(()=>sent.filter(x=>x.action==="backup-target.credentials").length).toBe(2);
  expect(sent.at(-1).credentials.recoveryKey).toBe(recoveryKey);
  await expect(credentials.getByLabel("Recovery key (hex)",{exact:true})).toHaveValue("");

});

test("NAS and S3 copies and retrieval share the central and per-VM backup views", async ({
  page,
}) => {
  const targetId = "cccccccccccccccccccccccccccccccc",
    set = {
      id: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
      vmId: uuid,
      vmName: "Fixture VM",
      status: "completed",
      created: "2026-11-17T12:00:00Z",
      mode: "stopped-full",
      consistency: "shutdown",
      bytes: 1048576,
    };
  const changes: any[] = [],
    queries: URLSearchParams[] = [];
  await page.route("**/api.php*", async (route) => {
    const req = route.request(),
      q = new URL(req.url()).searchParams;
    if (req.method() === "POST") {
      const body = JSON.parse(
        new URLSearchParams(req.postData()!).get("payload")!,
      );
      if (body.action === "plan") {
        changes.push(body.change);
        return route.fulfill({
          json: {
            id: "external-plan",
            change: body.change,
            expires: new Date(Date.now()+120000).toISOString(),
            before: { destination: "/mnt/pool/restores", requiredBytes: 2**30, availableBytes: 4*2**30, memoryMiB: 4096 },
            summary: "Verified copy",
          },
        });
      }
    }
    if (q.get("resource") === "settings")
      return route.fulfill({
        json: {
          enabled: true,
          allowChanges: true,
          stateDirectory: "/mnt/pool/state",
          backupDirectory: "/mnt/pool/backups",
          restoreDirectory: "/mnt/pool/restores",
          organization: {},
          backupTargets: [{ id: targetId, name: "Cloud archive", kind: "s3", keepCopies:2, endpoint: "https://fixture.upcloudobjects.com" }],
        },
      });
    if(q.get("resource")==="cloud-retention"){
      return route.fulfill({json:{destination:targetId,keep:2,candidates:0,candidateBytes:0,rows:[
        {id:set.id,name:q.has("vmId")?"Scoped preview":"Central preview",bytes:1024,decision:"keep",reason:"Within the per-VM retention limit."}]}});
    }
    if(q.get("resource")==="cloud-progress") {
      expect(q.get("vmId")).toBe(uuid);
      return route.fulfill({json:[{setId:set.id,destinationId:targetId,transfer:{
        phase:"download",totalBytes:1048576,phaseBytes:524288,sentBytes:0,receivedBytes:524288,
        verifiedBytes:0,elapsedSeconds:2,bytesPerSecond:262144,remainingSeconds:2}}]});
    }
    if (q.get("resource") === "backups")
      return route.fulfill({
        json: { configured: true, directory: "/mnt/pool/backups", vmId: q.get("vmId") || undefined, sets: [set] },
      });
    if (q.get("resource") === "external-chains") return route.fulfill({json:{sets:[{...set,mode:"incremental"}]}});
    if (q.get("resource") === "external-backups") {
      queries.push(q);
      return route.fulfill({ json: { sets: [set] } });
    }
    return route.fallback();
  });
  await page.reload();
  await page
    .getByRole("navigation", { name: "Advanced VM navigation" })
    .getByRole("button", { name: "Backup center", exact: true })
    .click();
  const panel = page
    .locator("section.avm-card")
    .filter({
      has: page.getByRole("heading", {
        name: "External backup copies",
        exact: true,
      }),
    });
  await openComponentSettings(page, "External backup copies");
  await expect(panel.getByText("256 KiB/s",{exact:true})).toBeVisible();
  await panel
    .getByRole("button", { name: "Review external copy", exact: true })
    .click();
  expect(changes[0]).toEqual({
    kind: "backup.copy",
    mode: "external",
    vmId: uuid,
    target: set.id,
    value: targetId,
  });
  await recoveryChoice(page, "Backup sets", "External backup copies").click();
  await page.getByRole("button",{name:"Preview retention"}).click();
  await expect(page.getByRole("row").filter({hasText:"Central preview"})).toContainText("Keep");
  await expect(
    page.getByRole("combobox", { name: "External backup set", exact: true }),
  ).toContainText("Fixture VM");
  await page
    .getByRole("button", { name: "Review retrieval", exact: true })
    .click();
  expect(changes[1]).toEqual({
    kind: "backup.retrieve",
    mode: "external",
    vmId: uuid,
    target: set.id,
    value: targetId,
  });
  expect(queries[0].get("vmId")).toBeNull();
  async function reviewChain() {
    const format = page.getByRole("combobox", {name:"Backup format"});
    await format.selectOption("external-chains");
    await page.getByRole("button", {name:"Review chain retrieval"}).click();
    expect(changes.at(-1)).toEqual({kind:"backup.retrieve-chain",mode:"external",vmId:uuid,target:set.id,value:targetId});
    await expect(page.getByRole("button",{name:"Preview retention"})).toHaveCount(0);
    await format.selectOption("external-backups");
  }
  async function reviewCloudTest() {
    await page.getByLabel("Restore test checks").selectOption("windows-secure");
    await page.getByRole("button", {name:"Test restore from UpCloud", exact:true}).click();
    await expect(page.getByText(/Required space including reserve 1.00 GiB/)).toContainText("Available pool space 4.00 GiB");
    await expect(page.getByRole("button", {name:"Start isolated restore test"})).toBeEnabled();
    expect(changes.at(-1)).toEqual({kind:"restore.external-test", mode:"external", vmId:uuid,
      value:targetId, target:set.id, extra:"windows-secure"});
  }
  await expect(page.getByRole("progressbar",{name:"Retrieving backup parts"})).toBeVisible();
  await reviewCloudTest();
  await reviewChain();
  // Follow a local set to the same VM, then inspect the external catalogue scoped to its UUID.
  await recoveryChoice(page, "Backup sets", /Fixture VM/).click();
  await page
    .getByRole("button", { name: "Open VM backups", exact: true })
    .click();
  await recoveryChoice(page, "Backup sets", "External backup copies").click();
  await page.getByRole("button",{name:"Preview retention"}).click();
  await expect(page.getByRole("row").filter({hasText:"Scoped preview"})).toContainText("Keep");
  await expect.poll(() => queries.at(-1)?.get("vmId")).toBe(uuid);
  await expect(
    page.getByRole("button", { name: "Review retrieval", exact: true }),
  ).toBeEnabled();
  await expect(page.getByText("Backup response belongs to another selection.", {exact:true})).toHaveCount(0);
  await expect(page.getByRole("progressbar",{name:"Retrieving backup parts"})).toBeVisible();
  await reviewCloudTest();
  await reviewChain();
  await page.screenshot({
    path: "test-results/external-backup-retrieval.png",
    fullPage: true,
  });
});

test("file recovery shares volume browsing and verified exports between central and VM backups",async({page})=>{
 const set={id:"f".repeat(32),vmId:uuid,vmName:"Linux test",created:"2026-11-17T12:00:00Z",mode:"stopped-full",status:"completed",storedBytes:128,diskTargets:["vda"]};
 const jobs:any[]=[],plans=new Map<string,any>(),changes:any[]=[];
 await page.route("**/api.php*",async route=>{
  const req=route.request(),q=new URL(req.url()).searchParams;
  if(req.method()==="POST"){
   const body=JSON.parse(new URLSearchParams(req.postData()||"").get("payload")||"{}");
   if(body.action==="plan"){const id=(plans.size+1).toString(16).padStart(32,"0");const p={id,expires:new Date(Date.now()+120000).toISOString(),change:body.change,before:{requiredBytes:String(2**30),repository:"/mnt/ssd/backups",destination:"/mnt/ssd/restore",output:"/mnt/ssd/restore/files-"+id}};plans.set(id,p);changes.push(body.change);return route.fulfill({json:p})}
   if(body.action==="submit"){jobs.push({id:body.planId,state:"succeeded",updated:new Date(Date.now()).toISOString(),plan:plans.get(body.planId)});return route.fulfill({json:{id:body.planId}})}
  }
  if(q.get("resource")==="settings")return route.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/ssd/state",backupDirectory:"/mnt/ssd/backups",restoreDirectory:"/mnt/ssd/restore",organization:{}}});
  if(q.get("resource")==="backups")return route.fulfill({json:{configured:true,directory:"/mnt/ssd/backups",vmId:q.get("vmId")||undefined,sets:[set]}});
  if(q.get("resource")==="tasks")return route.fulfill({json:jobs});
  if(q.get("resource")==="backup-files"){
   const selection=plans.get(q.get("taskId")!)?.change;
   const result=selection.kind==="backup.files.export"?{sha256:"a".repeat(64)}:selection.format?{entries:[{name:"bewijs.txt",kind:"file",bytes:123,modified:"2026-11-17T12:00:00Z"},{name:"unsafe",kind:"special",blocked:"Symbolic links and special files cannot be recovered."}]}:{volumes:[{name:"vda1",filesystem:"ntfs3"},{name:"vda2",filesystem:"encrypted",blocked:"Encrypted volumes require an unlock workflow that is not supported yet."}]};
   return route.fulfill({json:{selection,result,output:selection.mode==="windows-vhdx"?"/mnt/ssd/restore/files-2/files/recovery.vhdx":selection.kind==="backup.files.export"?"/mnt/ssd/restore/files-1/files/bewijs.txt":undefined}});
  }
  return route.fallback();
 });
 await page.reload();await page.getByRole("navigation",{name:"Advanced VM navigation"}).getByRole("button",{name:"Backup center",exact:true}).click();
 const panel=page.locator("section.avm-card").filter({has:page.getByRole("heading",{name:"Recover individual files",exact:true})});
 await openComponentSettings(page, "Recover individual files");
 await panel.getByRole("button",{name:"Browse backup files",exact:true}).click();await expect(panel.getByText("vda1 · ntfs3",{exact:true})).toBeVisible();
 await expect(panel.getByRole("button",{name:"Browse files",exact:true}).nth(1)).toBeDisabled();
 await panel.getByRole("button",{name:"Browse files",exact:true}).first().click();await expect(panel.getByText("bewijs.txt",{exact:true})).toBeVisible();await expect(panel).toContainText("Symbolic links and special files cannot be recovered.");
 await panel.getByRole("button",{name:"Review file export"}).click();await panel.getByRole("button",{name:"Export file to pool"}).click();await expect(panel).toContainText("/mnt/ssd/restore/files-1/files/bewijs.txt");
 expect(changes.map(c=>c.kind)).toEqual(["backup.files.browse","backup.files.browse","backup.files.export"]);
 expect(changes[2]).toEqual({kind:"backup.files.export",mode:"read-only",vmId:uuid,target:set.id,value:"vda",format:"vda1",extra:"bewijs.txt"});
 await page.getByRole("button",{name:"Open VM backups"}).click();
 await openComponentSettings(page, "Recover individual files");
 await expect(panel).toContainText("/mnt/ssd/restore/files-1/files/bewijs.txt");
 await page.getByRole("button",{name:"Open in backup management"}).click();
 await openComponentSettings(page, "Recover individual files");
 await expect(panel).toContainText("/mnt/ssd/restore/files-1/files/bewijs.txt");
 await panel.getByRole("button",{name:"Review Windows recovery disk"}).click();
 await expect(panel).toContainText("1.00 GiB");
 expect(jobs).toHaveLength(3);
 expect(changes.at(-1)).toMatchObject({kind:"backup.files.export",mode:"windows-vhdx",vmId:uuid,target:set.id,value:"vda"});
 await panel.getByRole("button",{name:"Export verified VHDX"}).click();
 await expect(panel).toContainText("recovery.vhdx");
 await expect(panel).toContainText("Read-only");
 await page.screenshot({path:"test-results/backup-file-recovery.png",fullPage:true});
 await page.setViewportSize({width:390,height:844});expect(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth)).toBe(true);
});

test("incremental points link both ways and require a reviewed independent reconstruction", async ({page}) => {
 const set={id:"d".repeat(32),vmId:uuid,vmName:"Linux test",created:"2026-11-17T12:00:00Z",mode:"incremental",status:"completed",storedBytes:66100,virtualBytes:16*1024*1024,chainLength:2,parentSet:"a".repeat(32),diskTargets:["vda"]};
 const reviews:any[]=[], submits:any[]=[];
 await page.route("**/api.php*",async route=>{
  const req=route.request(),q=new URL(req.url()).searchParams;
  if(req.method()==="POST"){
   const body=JSON.parse(new URLSearchParams(req.postData()||"").get("payload")||"{}");
   if(body.action==="plan"){reviews.push(body.change);return route.fulfill({json:{id:"b".repeat(32),expires:new Date(Date.now()+120000).toISOString(),change:body.change,before:{bytes:String(64*1024*1024)}}})}
   if(body.action==="submit"){submits.push(body);return route.fulfill({json:{id:body.planId}})}
  }
  if(q.get("resource")==="settings")return route.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/ssd/state",backupDirectory:"/mnt/ssd/backups",restoreDirectory:"/mnt/ssd/restore",organization:{},backupTargets:[{id:"c".repeat(32),name:"Backup NAS",kind:"nas"}]}});
  if(q.get("resource")==="backups")return route.fulfill({json:{configured:true,directory:"/mnt/ssd/backups",vmId:q.get("vmId")||undefined,sets:[set]}});
  return route.fallback();
 });
 await page.reload();await page.getByRole("navigation",{name:"Advanced VM navigation"}).getByRole("button",{name:"Backup center",exact:true}).click();
 const panel=page.getByRole("article");
 await expect(panel).toContainText("Incremental recovery point");await expect(panel).toContainText("Required recovery points");await expect(panel).toContainText(set.parentSet);
 await expect(panel.getByRole("button",{name:"Review file export"})).toHaveCount(0);
 await expect(panel.getByRole("button",{name:"Review external copy"})).toHaveCount(0);
 await panel.getByRole("button",{name:"Open VM backups"}).click();await expect(panel).toContainText(set.id);
 await page.getByRole("button",{name:"Open in backup management"}).click();await expect(panel).toContainText(set.id);
 expect(submits).toHaveLength(0);
 await panel.getByRole("button",{name:"Review independent full backup"}).click();
 await expect(panel).toContainText("64 MiB");
 expect(reviews).toEqual([{kind:"backup.materialize",mode:"standalone",vmId:uuid,target:set.id,value:""}]);
 await panel.getByRole("button",{name:"Review incremental copy"}).click();
 expect(reviews.at(-1)).toEqual({kind:"backup.copy-chain",mode:"external",vmId:uuid,target:set.id,value:"c".repeat(32)});
 expect(submits).toHaveLength(0);
 await page.screenshot({path:"test-results/incremental-recovery-point.png",fullPage:true});
 await page.setViewportSize({width:390,height:844});expect(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth)).toBe(true);
 await panel.getByRole("button",{name:"Reconstruct full backup",exact:true}).click();expect(submits).toHaveLength(1);
});

test("incremental capture automatically explains snapshot restrictions and reviews the selected parent",async({page})=>{
 let snapshots:any[]=[{id:"native-one",name:"recover to begin",source:"native"}];
 const reviews:any[]=[];let submitted=0;
 const parent={id:"a".repeat(32),vmId:uuid,vmName:"Linux test",created:"2026-11-17T12:00:00Z",mode:"incremental-base",status:"completed",storedBytes:4096};
 await page.route("**/api.php*",async route=>{
  const req=route.request(),q=new URL(req.url()).searchParams;
  if(req.method()==="POST"){
   const body=JSON.parse(new URLSearchParams(req.postData()||"").get("payload")||"{}");
   if(body.action==="plan"){reviews.push(body.change);return route.fulfill({json:{id:"b".repeat(32),expires:new Date(Date.now()+120000).toISOString(),change:body.change,before:{bytes:String(64*1024*1024)}}})}
   if(body.action==="submit"){submitted++;return route.fulfill({json:{id:body.planId}})}
  }
  if(q.get("resource")==="settings")return route.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/ssd/state",backupDirectory:"/mnt/ssd/backups",organization:{}}});
  if(q.get("resource")==="vms")return route.fulfill({json:[{uuid,name:"Linux test",state:"running",saved:definition,active:definition,capabilities:{}}]});
  if(q.get("resource")==="backups")return route.fulfill({json:{configured:true,directory:"/mnt/ssd/backups",vmId:q.get("vmId")||undefined,sets:[parent]}});
  if(q.get("resource")==="snapshots")return route.fulfill({json:{vmId:uuid,complete:true,entries:snapshots,warnings:[]}});
  return route.fallback();
 });
 const open=async()=>{
  await openInventory(page);await page.getByRole("button",{name:"Linux test",exact:true}).click();
  await page.getByRole("button",{name:"VM backups",exact:true}).last().click();
  await recoveryChoice(page,"Backup sets",/^Create backup/).click();
 };
 await open();
 const panel=page.locator("section.avm-card").filter({has:page.getByRole("heading",{name:"Incremental disk backup",exact:true})});
 await expect(panel).toContainText("Existing snapshots block incremental capture. recover to begin");
 await expect(panel.getByRole("button",{name:"Review incremental backup"})).toBeDisabled();expect(reviews).toHaveLength(0);
 snapshots=[];await open();
 await expect(panel.getByRole("button",{name:"Review incremental backup"})).toBeEnabled();
 await expect(panel.getByLabel("Incremental parent",{exact:true})).toHaveValue(parent.id);
 await panel.getByRole("button",{name:"Review incremental backup"}).click();
 expect(reviews[0]).toEqual({kind:"backup.incremental",mode:"next",vmId:uuid,target:parent.id,value:"crash"});
 await panel.getByLabel("Incremental parent",{exact:true}).selectOption("");
 await expect(panel.getByRole("button",{name:"Create recovery point",exact:true})).toHaveCount(0);
 await panel.getByRole("button",{name:"Review incremental backup"}).click();expect(reviews[1].mode).toBe("base");
 await panel.getByRole("button",{name:"Create recovery point",exact:true}).click();expect(submitted).toBe(1);
});

test("whole-chain cleanup is reviewed centrally and per VM and resumes only by explicit action", async ({page})=>{
 const point={id:"d".repeat(32),vmId:uuid,vmName:"Home services",created:"2026-11-17T12:00:00Z",mode:"incremental",status:"completed",storedBytes:66100,chainLength:2,parentSet:"a".repeat(32),diskTargets:["vda"]};
 let sets:any[]=[point];const changes:any[]=[];let submits=0;
 await page.route("**/api.php*",async route=>{
  const req=route.request(),q=new URL(req.url()).searchParams;
  if(req.method()==="POST"){
   const body=JSON.parse(new URLSearchParams(req.postData()||"").get("payload")||"{}");
   if(body.action==="plan"){changes.push(body.change);return route.fulfill({json:{id:"b".repeat(32),expires:new Date(Date.now()+120000).toISOString(),change:body.change,before:{points:"2"}}})}
   if(body.action==="submit"){submits++;return route.fulfill({json:{id:body.planId}})}
  }
  if(q.get("resource")==="settings")return route.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/ssd/state",backupDirectory:"/mnt/ssd/backups",organization:{}}});
  if(q.get("resource")==="backups")return route.fulfill({json:{configured:true,directory:"/mnt/ssd/backups",vmId:q.get("vmId")||undefined,sets}});
  if(q.get("resource")==="snapshots")return route.fulfill({json:{vmId:uuid,complete:true,entries:[],warnings:[]}});
  return route.fallback();
 });
 const central=async()=>{await page.reload();await page.getByRole("navigation",{name:"Advanced VM navigation"}).getByRole("button",{name:"Backup center",exact:true}).click()};
 await central();await expect(page.getByRole("heading",{name:"Incremental chain cleanup"})).toBeVisible();
 await page.getByRole("button",{name:"Open VM backups"}).click();await expect(page.getByLabel("Complete chains to keep")).toHaveValue("2");
 await page.getByRole("button",{name:"Open in backup management"}).click();
 await page.getByLabel("Complete chains to keep").selectOption("1");
 await page.getByRole("button",{name:"Review old chain cleanup"}).click();
 expect(changes[0]).toEqual({kind:"backup.prune-chains",mode:"whole-chains",vmId:uuid,target:"",value:"1"});
 await expect(page.getByText("Recovery points to remove · 2.",{exact:false})).toBeVisible();expect(submits).toBe(0);
 await page.getByLabel("Complete chains to keep").selectOption("2");await expect(page.getByRole("button",{name:"Remove old chains",exact:true})).toHaveCount(0);
 sets=[{...point,id:"c".repeat(32),mode:"incremental-retirement",status:"incomplete"}];await central();
 await expect(page.getByRole("heading",{name:"Selected backup unavailable"})).toBeVisible();
 await expect(page.getByRole("button",{name:"Review interrupted cleanup"})).toHaveCount(0);
 await recoveryChoice(page,"Backup sets",/cccccccc/).click();
 await expect(page.getByRole("heading",{name:"Interrupted chain cleanup"})).toBeVisible();
 await expect(page.getByRole("button",{name:"Reconstruct full backup",exact:true})).toHaveCount(0);
 await page.getByRole("button",{name:"Review interrupted cleanup"}).click();
 expect(changes[1]).toEqual({kind:"backup.prune-chains",mode:"resume",vmId:uuid,target:"c".repeat(32),value:""});expect(submits).toBe(0);
 await page.screenshot({path:"test-results/incremental-chain-cleanup.png",fullPage:true});
 await page.getByRole("button",{name:"Resume chain cleanup",exact:true}).click();expect(submits).toBe(1);
});

test("incremental retention policy is opt-in and shares values across central and VM views",async({page})=>{
 const other="bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee";
 let settings:any={revision:"policy-1",version:1,enabled:true,allowChanges:true,stateDirectory:"/mnt/ssd/state",backupDirectory:"/mnt/ssd/backups",organization:{},incrementalRetention:{[other]:{keepChains:2,baseEvery:7}},retainBackups:{[uuid]:4}};
 let saves=0,operations=0;
 await page.route("**/api.php*",async route=>{
  const req=route.request(),q=new URL(req.url()).searchParams;
  if(req.method()==="POST"){
   const body=JSON.parse(new URLSearchParams(req.postData()||"").get("payload")||"{}");
   if(body.action==="settings.apply"){saves++;settings={...body.settings,revision:"policy-"+(saves+1)};return route.fulfill({json:{changed:true}})}
   operations++;return route.fulfill({status:409,json:{error:"No operation expected"}});
  }
  if(q.get("resource")==="settings")return route.fulfill({json:settings});
  return route.fallback();
 });
 await openInventory(page);await page.getByRole("button",{name:"Home services",exact:true}).click();await page.getByRole("main").getByRole("button",{name:"VM backups",exact:true}).click();
 await recoveryChoice(page,"Backup sets","VM backup policy").click();
 const enabled=page.getByLabel("Automatically rotate and clean incremental chains",{exact:true});
 await expect(enabled).not.toBeChecked();await expect(page.getByLabel("Complete chains to keep")).toBeDisabled();
 await enabled.check();await page.getByLabel("Complete chains to keep").fill("3");await page.getByLabel("Start a new full base every N recovery points").fill("7");expect(saves).toBe(0);
 await page.getByRole("button",{name:"Save incremental chain policy"}).click();await expect.poll(()=>saves).toBe(1);
 expect(settings.incrementalRetention).toEqual({[other]:{keepChains:2,baseEvery:7},[uuid]:{keepChains:3,baseEvery:7}});expect(settings.retainBackups).toEqual({[uuid]:4});expect(operations).toBe(0);
 await page.getByRole("button",{name:"Open in backup management"}).click();await expect(enabled).toBeChecked();await expect(page.getByLabel("Complete chains to keep")).toHaveValue("3");
 await page.getByLabel("Start a new full base every N recovery points").fill("32");await page.getByRole("button",{name:"Save incremental chain policy"}).click();await expect(page.getByText(/combined limit of 48/)).toBeVisible();expect(saves).toBe(1);
 await enabled.uncheck();await page.getByRole("button",{name:"Save incremental chain policy"}).click();await expect.poll(()=>saves).toBe(2);expect(settings.incrementalRetention).toEqual({[other]:{keepChains:2,baseEvery:7}});
});

async function mediaFixture(page: Page, options: {stopped?: boolean; savedOnly?: boolean; failure?: string; differing?: boolean} = {}) {
  const optical = {target:"sda", bus:"sata", supported:true, controller:"sata:0", position:"0:0:0", source:"/mnt/fast/old.iso"};
  const vm = {uuid, name:"Simple media", state:options.stopped ? "shut off":"running", saved:{...definition,optical:[{...optical}]},
    ...(!options.stopped ? {active:{...definition,optical:options.savedOnly ? [] : [{...optical,source:options.differing ? "/mnt/fast/live.iso" : optical.source}]}} : {}),
    capabilities:{"media.mount":{available:true,modes:["live","both","config"]},"media.eject":{available:true,modes:["live","both","config"]}}};
  if(options.stopped) Object.values(vm.capabilities).forEach(c=>c.modes=["config"]);
  const counts={plans:0,submits:0,polls:0,changes:[] as any[]};
  let latest: any;
  await mockHostPathPicker(page);
  await page.route("**/api.php*",async route=>{
    const req=route.request(), q=new URL(req.url()).searchParams;
    if(req.method()==="POST") {
      expect(req.headers()["x-advanced-vm-csrf"]).toBe("fixture-token");
      const params=new URLSearchParams(req.postData()!);expect(params.get("csrf_token")).toBe("fixture-token");
      const body=JSON.parse(params.get("payload")!);
      if(body.action==="plan") {
        counts.plans++;counts.changes.push(body.change);
        if(options.failure==="path") return route.fulfill({status:409,json:{error:"ISO pool unavailable"}});
        const beforeScopes:any={};
        if(body.change.mode!=="config") beforeScopes.live={value:vm.active?.optical[0]?.source};
        if(body.change.mode!=="live") beforeScopes.config={value:vm.saved.optical[0].source};
        if(options.failure==="drift") beforeScopes.live.value="/mnt/fast/someone-else.iso";
        latest={id:"e".repeat(32),change:body.change,beforeScopes,expires:new Date(Date.now()+60000).toISOString()};
        return route.fulfill({json:latest});
      }
      if(body.action==="submit") {
        counts.submits++;expect(body.planId).toBe(latest.id);expect(body.key).toBe(latest.id);
        if(options.failure==="lost-submit")return route.abort();
        return route.fulfill({json:{id:"f".repeat(32)}});
      }
      throw Error("Unexpected media mutation");
    }
    if(q.get("resource")==="vms")return route.fulfill({json:[vm]});
    if(q.get("resource")==="settings")return route.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/fast/state",organization:{},monitoring:false}});
    if(q.get("resource")==="task-history") {
      counts.polls++;expect(q.get("vmId")).toBe(uuid);expect(q.get("taskId")).toBe("f".repeat(32));
      const failed=options.failure==="refusal";
      if(!failed){
        if(latest.change.mode!=="config")vm.active!.optical[0].source=latest.change.value;
        if(latest.change.mode!=="live")vm.saved.optical[0].source=latest.change.value;
      }
      return route.fulfill({json:{jobs:[{id:"f".repeat(32),state:failed?"failed":"succeeded",liveVerified:!failed,savedVerified:!failed,message:failed?"Guest has locked tray":"",plan:latest}]}});
    }
    return route.fallback();
  });
  await page.reload();
  await page.getByRole("button",{name:vm.name,exact:true}).click();
  await page.getByRole("button",{name:"Disks",exact:true}).click();
  await deviceChoice(page,"Storage","sda").click();
  return {counts,vm,card:page.getByRole("region",{name:"CD-ROM media",exact:true})};
}

test("simple ISO controls load from the native picker and eject without review or leaving Storage",async({page})=>{
  const {counts,card,vm}=await mediaFixture(page);
  await expect(card.getByLabel("Apply media change")).toHaveValue("both");
  await card.getByLabel("ISO image path",{exact:true}).click();
  await card.getByRole("button",{name:"installation.iso",exact:true}).click();
  expect(counts.submits).toBe(0);
  await card.getByRole("button",{name:"Load ISO",exact:true}).click();
  await expect(card.getByText("installation.iso",{exact:true})).toBeVisible();
  expect(counts.plans).toBe(1);expect(counts.submits).toBe(1);expect(vm.active!.optical[0].source).toBe(vm.saved.optical[0].source);
  await expect(page.getByRole("button",{name:"Apply reviewed change",exact:true})).toHaveCount(0);
  await card.getByRole("button",{name:"Eject ISO",exact:true}).click();
  await expect(card.getByText("Empty drive",{exact:true})).toBeVisible();
  await expect(card.getByRole("button",{name:"Eject ISO",exact:true})).toBeDisabled();
  expect(counts.submits).toBe(2);expect(counts.changes[1].value).toBe("");
  await page.screenshot({path:test.info().outputPath("simple-media.png"),fullPage:true});
});

for(const options of [{stopped:true},{savedOnly:true},{differing:true}])test("simple ISO controls select applicable scope "+JSON.stringify(options),async({page})=>{
  const {card,counts,vm}=await mediaFixture(page,options);
  const mode=options.differing ? "live":"config";
  await expect(card.getByLabel("Apply media change")).toHaveValue(mode);
  if(!options.differing)await expect(card.getByLabel("Apply media change").locator("option")).toHaveCount(1);
  await card.getByRole("button",{name:"Eject ISO",exact:true}).click();
  await expect.poll(()=>counts.submits).toBe(1);
  await expect.poll(()=>counts.polls).toBe(1);
  expect(counts.changes[0].mode).toBe(mode);
  if(options.differing)expect(vm.saved.optical[0].source).toBe("/mnt/fast/old.iso");
});

for(const failure of ["path","drift","refusal","lost-submit"])test("simple ISO controls handle "+failure+" without replay",async({page})=>{
  const {card,counts}=await mediaFixture(page,{failure});
  await card.getByLabel("ISO image path",{exact:true}).fill("/mnt/fast/replacement.iso");
  // Two events while a plan is in flight must still produce only one task.
  await card.getByRole("button",{name:"Load ISO",exact:true}).evaluate((b:HTMLButtonElement)=>{b.click();b.click()});
  await expect(card.getByRole("status")).toHaveClass(/avm-error/);
  expect(counts.plans).toBe(1);expect(counts.submits).toBe(["path","drift"].includes(failure)?0:1);
  if(failure!=="path")await expect(card.getByRole("button",{name:"Load ISO",exact:true})).toBeDisabled();
  if(failure==="refusal")await expect(card.getByRole("status")).toContainText("Guest has locked tray");
  if(failure==="drift")await expect(card.getByRole("status")).toContainText("media changed");
});

test("simple ISO controls cancel an unsubmitted plan after leaving the drive",async({page})=>{
  const {card,counts}=await mediaFixture(page);
  let release!:()=>void, waiting=false;
  const gate=new Promise<void>(resolve=>{release=resolve});
  await page.route("**/api.php",async route=>{
    const body=JSON.parse(new URLSearchParams(route.request().postData()||"").get("payload")||"{}");
    if(body.action==="plan"){waiting=true;await gate;}
    await route.fallback();
  });
  await card.getByLabel("ISO image path",{exact:true}).fill("/mnt/fast/replacement.iso");
  await card.getByRole("button",{name:"Load ISO",exact:true}).click();
  await expect.poll(()=>waiting).toBe(true);
  await page.getByRole("button",{name:"Back to overview",exact:true}).click();
  release();
  await expect.poll(()=>counts.plans).toBe(1);
  await expect(card).toHaveCount(0);
  expect(counts.submits).toBe(0);
});

// Power uses the durable plan/submit API without a separate review view.
async function powerFixture(page: Page, state="running", extra: {dependencies?:boolean; held?:boolean; drift?:boolean; lost?:boolean; failure?:boolean; existing?:boolean; planDelay?:number}={}) {
  const key="a".repeat(32),task="b".repeat(32),parent="bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee",second="cccccccc-bbbb-cccc-dddd-eeeeeeeeeeee";
  const data={state,plans:0,submits:0,finished:!extra.held,change:{kind:extra.existing?"vm.shutdown":"",vmId:uuid,mode:"power",target:"",value:""}};
  function job(){return {id:task,plan:{change:data.change},state:data.finished?(extra.failure?"recovery_required":"succeeded"):"running",stage:"waiting_for_power_state",message:extra.failure?"guest did not reach the requested state before timeout":"",liveVerified:true,savedVerified:true};}
  await page.route("**/api.php*",async r=>{
    const req=r.request(),q=new URL(req.url()).searchParams,resource=q.get("resource");
    if(resource==="settings")return r.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/cache/private",monitoring:false,sampleSeconds:60,organization:{},startupRules:extra.dependencies?{[uuid]:{after:[second,parent],ready:"running",timeout:60},[parent]:{after:[],ready:"running",timeout:60},[second]:{after:[],ready:"running",timeout:60}}:{}}});
    if(resource==="vms")return r.fulfill({json:[{uuid,name:"Direct power",state:data.state,revision:"one",active:data.state==="shut off"?undefined:definition,saved:definition,capabilities:{}},{uuid:parent,name:"Database prerequisite",state:"shut off",revision:"two",saved:definition,capabilities:{}}]});
    if(resource==="tasks")return r.fulfill({json:extra.existing?[job()]:[]});
    if(resource==="task-history"){
      expect(q.get("vmId")).toBe(uuid);expect(q.get("taskId")).toBe(task);
      if(data.finished&&!extra.failure)data.state=({"vm.start":"running","startup.start":"running","vm.shutdown":"shut off","vm.pause":"paused","vm.resume":"running","vm.restart":"running"} as any)[data.change.kind];
      return r.fulfill({json:{jobs:[job()]}});
    }
    if(req.method()==="POST"){
      expect(req.headers()["x-advanced-vm-csrf"]).toBe("fixture-token");
      const params=new URLSearchParams(req.postData()!);expect(params.get("csrf_token")).toBe("fixture-token");
      const body=JSON.parse(params.get("payload")!);
      if(body.action==="plan"){
        data.plans++;data.change=body.change;
        if(extra.planDelay)await new Promise(resolve=>setTimeout(resolve,extra.planDelay));
        return r.fulfill({json:{id:key,change:body.change,before:{state:extra.drift?"paused":data.state,order:parent+","+second+","+uuid},expires:new Date(Date.now()+120000).toISOString()}});
      }
      if(body.action==="submit"){
        data.submits++;expect(body.planId).toBe(key);expect(body.key).toBe(key);
        if(extra.lost)return r.abort("connectionfailed");
        return r.fulfill({json:job()});
      }
    }
    return r.fallback();
  });
  await page.reload();await page.getByRole("button",{name:"Direct power",exact:true}).click();
  return data;
}
const powerMenu=(page:Page)=>page.locator(".avm-power-menu");
async function clickPower(page:Page,label:string){await powerMenu(page).locator("summary").click();await powerMenu(page).getByRole("button",{name:label,exact:true}).click();}
for(const [state,label,complete] of [["shut off","Start VM","VM started."],["running","Shut down","VM shut down."],["paused","Resume","VM resumed."]]){
  test(`direct power ${label} verifies inline without leaving the current tab`,async({page})=>{
    const d=await powerFixture(page,state);
    await page.locator("nav.avm-vm-rail").getByRole("button",{name:"Network",exact:true}).click();
    await clickPower(page,label);
    await expect(page.locator(".avm-power-status")).toContainText(complete);
    await expect(page.locator("nav.avm-vm-rail").getByRole("button",{name:"Network",exact:true})).toHaveAttribute("aria-current","page");
    expect(d.submits).toBe(1);expect(d.plans).toBe(1);
  });
}
test("direct power restart and pause confirm inline, with cancel and Escape submitting nothing",async({page})=>{
  const d=await powerFixture(page);
  await clickPower(page,"Restart VM");
  const confirm=page.getByRole("group",{name:"Confirm power action"});
  await expect(confirm).toContainText("applies saved hardware changes");
  await confirm.getByRole("button",{name:"Cancel",exact:true}).click();expect(d.plans).toBe(0);
  await clickPower(page,"Pause");await confirm.getByRole("button",{name:"Confirm pause"}).press("Escape");expect(d.submits).toBe(0);
  await clickPower(page,"Restart VM");await confirm.getByRole("button",{name:"Confirm restart"}).click();
  await expect(page.locator(".avm-power-status")).toContainText("VM restarted.");expect(d.submits).toBe(1);
});
test("direct power startup lists the dependent VMs before submitting",async({page})=>{
  const d=await powerFixture(page,"shut off",{dependencies:true});
  await clickPower(page,"Start VM");
  const confirm=page.getByRole("group",{name:"Confirm power action"});
  await expect(confirm.locator("li")).toHaveText(["Database prerequisite","cccccccc-bbbb-cccc-dddd-eeeeeeeeeeee","Direct power"]);expect(d.plans).toBe(0);
  await confirm.getByRole("button",{name:"Start with dependencies"}).click();
  await expect(page.locator(".avm-power-status")).toContainText("Startup dependencies completed.");expect(d.change.kind).toBe("startup.start");expect(d.submits).toBe(1);
});
test("direct power blocks double clicks and keeps pending status after changing tabs",async({page})=>{
  const d=await powerFixture(page,"running",{held:true});
  await clickPower(page,"Shut down");
  await expect(page.locator(".avm-power-status")).toContainText("Waiting for graceful shutdown");
  await page.locator("nav.avm-vm-rail").getByRole("button",{name:"Hardware",exact:true}).click();
  await powerMenu(page).locator("summary").click();await expect(powerMenu(page).getByRole("button",{name:"Shut down",exact:true})).toBeDisabled();
  expect(d.submits).toBe(1);d.finished=true;
  await expect(page.locator(".avm-power-status")).toContainText("VM shut down.");
});
test("direct power reattaches an existing daemon task after page reload",async({page})=>{
  const d=await powerFixture(page,"running",{held:true,existing:true});
  await expect(page.locator(".avm-power-status")).toContainText("Waiting for graceful shutdown");
  await powerMenu(page).locator("summary").click();await expect(powerMenu(page).getByRole("button",{name:"Shut down",exact:true})).toBeDisabled();
  d.finished=true;await expect(page.locator(".avm-power-status")).toContainText("VM shut down.");expect(d.submits).toBe(0);
});
test("direct power refuses changed VM state before submission",async({page})=>{
  const flags={drift:true};const d=await powerFixture(page,"running",flags);await clickPower(page,"Shut down");
  await expect(page.locator(".avm-power-status")).toContainText("The VM state or startup policy changed");expect(d.submits).toBe(0);
  flags.drift=false;await page.locator(".avm-power-status").getByRole("button",{name:"Refresh VM"}).click();
  await clickPower(page,"Shut down");await expect(page.locator(".avm-power-status")).toContainText("VM shut down.");expect(d.submits).toBe(1);
});
test("direct power never replays a lost submit response",async({page})=>{
  const d=await powerFixture(page,"running",{lost:true});await clickPower(page,"Shut down");
  await expect(page.locator(".avm-power-status")).toContainText("The operation may already have started");
  await page.locator("nav.avm-vm-rail").getByRole("button",{name:"Disks",exact:true}).click();
  await powerMenu(page).locator("summary").click();await expect(powerMenu(page).getByRole("button",{name:"Shut down",exact:true})).toBeDisabled();expect(d.submits).toBe(1);
});
test("direct power reports graceful shutdown timeout as attention, without forcing or retrying",async({page})=>{
  const d=await powerFixture(page,"running",{failure:true});await clickPower(page,"Shut down");
  await expect(page.locator(".avm-power-status")).toContainText("guest did not reach the requested state before timeout");
  await expect(page.locator(".avm-power-status").getByRole("button",{name:"Open task"})).toBeVisible();expect(d.submits).toBe(1);expect(d.state).toBe("running");
});
test("direct power cancels unsubmitted planning when navigating away",async({page})=>{
  const d=await powerFixture(page,"shut off",{planDelay:500});await clickPower(page,"Start VM");
  await page.getByRole("button",{name:"Back to overview",exact:true}).click();
  await expect.poll(()=>d.plans).toBe(1);
  await page.waitForTimeout(700);expect(d.submits).toBe(0);
});

test("macvtap destination changes default to live and saved, preserving reviewed scope", async ({page}) => {
  await enableChanges(page);
  await page.route("**/api.php?resource=settings",r=>r.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/test/state",organization:{}}}));
  const mac="52:54:00:42:00:17", nic={mac,type:"direct",hostDevice:"bond0",model:"virtio",link:"up",address:"0000:00:02.0",detachable:true,reconnectable:true};
  const vm={uuid,name:"Macvtap lab",state:"running",revision:"one",saved:{...definition,nics:[nic]},active:{...definition,nics:[{...nic,hostTarget:"macvtap2"}]},capabilities:{"nic.source":{available:true,modes:["config"]},"nic.reconnect":{available:true,modes:["live","both"]}}};
  await page.route("**/api.php?resource=vms",r=>r.fulfill({json:[vm]}));
  await page.route("**/api.php?resource=networks",r=>r.fulfill({json:{interfaces:[{name:"bond0",direct:true},{name:"bond0.77",direct:true,vlan:77,parent:"bond0"},{name:"br0",bridge:true,accessVLAN:true}]}}));
  const changes:any[]=[], submissions:string[]=[];
  await page.route("**/api.php",r=>{
    const b=JSON.parse(new URLSearchParams(r.request().postData()||"").get("payload")!);
    if(b.action==="submit"){submissions.push(b.planId);return r.fulfill({json:{id:"job"}})}
    expect(b.action).toBe("plan");changes.push(b.change);
    return r.fulfill({json:{id:"p"+changes.length,expires:new Date(Date.now()+60000).toISOString(),change:b.change,before:{change:"Reconnect reviewed adapter"}}});
  });
  await openInventory(page);await page.getByRole("button",{name:"Macvtap lab",exact:true}).click();await page.getByRole("button",{name:"Network",exact:true}).click();
  const destination=page.getByLabel("Destination network",{exact:true}),scope=page.getByLabel("Apply network change",{exact:true}),review=page.getByRole("button",{name:"Review network change"});
  await expect(scope).toHaveValue("both");await expect(review).toBeDisabled();
  await destination.selectOption("direct:bond0.77");await expect(scope).toHaveValue("both");
  await expect(page.getByText(/The VM keeps running. The adapter is briefly/)).toBeVisible();
  await review.click();const apply=page.getByRole("button",{name:"Reconnect live network and save",exact:true});await expect(apply).toBeVisible();
  await destination.selectOption("bridge:br0");await expect(apply).toHaveCount(0);
  await page.getByLabel("Access VLAN (optional)",{exact:true}).fill("23");await scope.selectOption("live");
  await page.getByLabel("Access VLAN (optional)",{exact:true}).fill("23");await review.click();
  await page.getByRole("button",{name:"Reconnect live network",exact:true}).click();await expect.poll(()=>submissions).toEqual(["p2"]);
  expect(changes).toEqual([{kind:"nic.reconnect",vmId:uuid,mode:"both",target:mac,value:"bond0.77",extra:"",networkType:"direct",accessVLAN:0},{kind:"nic.reconnect",vmId:uuid,mode:"live",target:mac,value:"br0",extra:"",networkType:"bridge",accessVLAN:23}]);
});

test("connected NIC default can be disabled and changing it invalidates the review", async ({page})=>{
  await enableChanges(page);await networkVM(page);await deviceChoice(page,"Network","Add network adapter").click();
  await page.getByLabel("Destination network",{exact:true}).selectOption("br0");
  const connected=page.getByLabel("Connect adapter",{exact:true});await expect(connected).toBeChecked();await expect(page.getByLabel("Adapter apply mode",{exact:true})).toHaveValue("both");
  const changes:any[]=[];
  await page.route("**/api.php",r=>{const b=JSON.parse(new URLSearchParams(r.request().postData()||"").get("payload")!);expect(b.action).toBe("plan");changes.push(b.change);return r.fulfill({json:{id:"p",change:b.change,expires:new Date(Date.now()+60000).toISOString(),beforeScopes:{}}})});
  const review=page.getByRole("button",{name:"Review adapter change",exact:true}),apply=page.getByRole("button",{name:"Apply reviewed adapter change",exact:true});
  await review.click();await expect(apply).toBeVisible();await connected.uncheck();await expect(apply).toHaveCount(0);await review.click();
  expect(changes.map(c=>c.linkState)).toEqual(["up","down"]);
});

test("hardware field editors stay with their component and submit only changed fields",async({page})=>{
 const disk={key:"disk:vda",title:"Disk tuning",help:"Disk tuning applies at the next full start. Unsafe write-cache modes are not offered.",offline:false,fields:[{key:"cache",label:"Cache mode",value:"writeback",choices:["","none","writethrough","writeback","directsync"]},{key:"io",label:"I/O backend",value:"",choices:["","native","threads","io_uring"]}]};
 const nic={key:"nic:0000:03:00.0",title:"Adapter hardware",help:"Adapter model, MAC address and queue changes need a full stop and start. Changing the MAC can change DHCP reservations and guest network settings.",offline:false,fields:[{key:"model",label:"Adapter model",value:"virtio-net",choices:["virtio","virtio-net","e1000e"]},{key:"queues",label:"VirtIO queues",value:"",minimum:1,maximum:256},{key:"mac",label:"MAC address",value:"52:54:00:12:34:56"}]};
 const platform={key:"platform",title:"Machine type",help:"Machine changes require a stopped VM.",offline:true,reason:"Machine changes with firmware state or a different chipset need a dedicated recovery workflow.",fields:[{key:"machine",label:"Machine type",value:"pc-q35-9.2"}]};
 const d={...definition,hardwareEditors:[disk,nic,platform],nics:[{...definition.nics[0],type:"bridge",address:"0000:03:00.0"}]};
 const vm={uuid,name:"Field editor guest",state:"running",saved:d,active:{...d,hardwareEditors:[{...disk,fields:disk.fields.map(f=>f.key==="cache"?{...f,value:"none"}:f)},nic,platform]},revision:"fixture",capabilities:{"hardware.edit":{available:true,modes:["config"]}}};
 await page.route("**/api.php?resource=vms",r=>r.fulfill({json:[vm]}));
 await page.route("**/api.php?resource=settings",r=>r.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/test/state",organization:{},monitoring:false}}));
 const changes:any[]=[];
 await page.route("**/api.php",r=>{const b=JSON.parse(new URLSearchParams(r.request().postData()||"").get("payload")!);expect(b.action).toBe("plan");changes.push(b.change);return r.fulfill({json:{id:"fields",expires:new Date(Date.now()+60000).toISOString(),change:b.change,before:{change:"Hardware settings reviewed"}}});});
 await page.reload();await page.getByRole("button",{name:vm.name,exact:true}).click();
 await page.getByRole("button",{name:"Disks",exact:true}).click();
  await openComponentSettings(page, "Disk tuning \u00b7 vda");
 const card=page.locator('[data-hardware-group="disk:vda"]');
 await expect(card.getByLabel("Cache mode",{exact:true})).toHaveValue("writeback");
 await expect(card.getByRole("button",{name:"Review hardware settings"})).toBeDisabled();
 await card.getByLabel("Cache mode",{exact:true}).selectOption("none");
 await card.getByLabel("I/O backend",{exact:true}).selectOption("native");
 await card.getByRole("button",{name:"Review hardware settings"}).click();
 await expect(card.getByRole("button",{name:"Save reviewed hardware settings"})).toBeVisible();
 expect(changes[0]).toEqual({kind:"hardware.edit",vmId:uuid,mode:"config",target:"disk:vda",value:JSON.stringify({cache:"none",io:"native"})});
 await card.getByLabel("I/O backend",{exact:true}).selectOption("threads");await expect(card.getByRole("button",{name:"Save reviewed hardware settings"})).toHaveCount(0);
 await page.getByRole("button",{name:"Network",exact:true}).click();
  await openComponentSettings(page, "Adapter hardware · 0000:03:00.0");
 const adapter=page.locator('[data-hardware-group="nic:0000:03:00.0"]');await expect(adapter).toBeVisible();
 await adapter.getByLabel("VirtIO queues").fill("2");
 await expect(adapter.getByRole("button",{name:"Review hardware settings"})).toBeDisabled();
 await expect(adapter).toContainText("Network queues require the virtio adapter model.");
 expect(changes).toHaveLength(1);
 await adapter.getByLabel("Adapter model",{exact:true}).selectOption("virtio");
 await adapter.getByRole("button",{name:"Review hardware settings"}).click();
 expect(JSON.parse(changes[1].value)).toEqual({model:"virtio",queues:"2"});
 await page.screenshot({path:test.info().outputPath("avm-hardware-network.png"),fullPage:true});
 await page.getByRole("button",{name:"Hardware",exact:true}).click();
 await page.getByRole("navigation",{name:"Hardware sections"}).getByRole("button",{name:/Machine and firmware/}).click();
 const machine=page.locator('[data-hardware-group="platform"]');await expect(machine.getByLabel("Machine type")).toBeDisabled();await expect(machine).toContainText("dedicated recovery workflow");
 await expect(machine.getByRole("button",{name:"Review hardware settings"})).toBeDisabled();
});

test("hardware policy offers explicit live and saved scopes without a power command",async({page})=>{
 const d={...definition,ioThreads:[1],hardwareEditors:[{key:"lifecycle",title:"Power event policies",help:"",offline:false,fields:[{key:"poweroff",label:"On power off",value:"destroy"},{key:"reboot",label:"On reboot",value:"restart"},{key:"crash",label:"On crash",value:"restart"}]}]};
 const vm={uuid,name:"Policy guest",state:"running",saved:d,active:d,revision:"fixture",capabilities:{"lifecycle.set":{available:true,modes:["live","both","config"]}}};
 await page.route("**/api.php?resource=vms",r=>r.fulfill({json:[vm]}));await page.route("**/api.php?resource=settings",r=>r.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/test/state",organization:{},monitoring:false}}));
 const changes:any[]=[];await page.route("**/api.php",r=>{const b=JSON.parse(new URLSearchParams(r.request().postData()||"").get("payload")!);expect(b.action).toBe("plan");changes.push(b.change);return r.fulfill({json:{id:"policy",expires:new Date(Date.now()+60000).toISOString(),change:b.change,before:{change:"Policy reviewed"}}});});
 await page.reload();await page.getByRole("button",{name:vm.name,exact:true}).click();await page.getByRole("button",{name:"Hardware",exact:true}).click();
 await page.getByRole("navigation",{name:"Hardware sections"}).getByRole("button",{name:"Power event policies",exact:true}).click();
 await page.getByLabel("Guest power event").selectOption("crash");await page.getByLabel("Event policy").selectOption("preserve");await page.getByLabel("Application mode").selectOption("live");await page.getByRole("button",{name:"Review hardware policy"}).click();
 expect(changes).toEqual([{kind:"lifecycle.set",vmId:uuid,mode:"live",target:"crash",value:"preserve",extra:""}]);
 await expect(page.getByRole("button",{name:"Apply reviewed hardware policy"})).toBeVisible();
});

test("VM summary groups guest and devices and keeps editing accessible on small screens", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1600, height: 950 });
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  const summary = page.locator(".avm-vm-summary");
  const panels = summary
    .locator(":scope > section")
    .filter({
      has: page.getByRole("heading", {
        name: /^(VM information|Disks and network)$/,
      }),
    });
  await expect(panels).toHaveCount(2);
  const tops = await panels.evaluateAll((els) =>
    els.map((el) => Math.round(el.getBoundingClientRect().top)),
  );
  expect(new Set(tops).size).toBe(1);
  await expect(summary.getByLabel("VM notes")).toBeHidden();
  await page.screenshot({ path: "dist/vm-overview-compact.png" });
  await page.setViewportSize({ width: 390, height: 844 });
  const dimensions = await summary.evaluate((el) => ({
    scroll: el.scrollWidth,
    width: el.clientWidth,
  }));
  expect(dimensions.scroll).toBeLessThanOrEqual(dimensions.width + 1);
  await summary
    .locator("summary")
    .filter({ hasText: /^Organization/ })
    .press("Enter");
  await expect(summary.getByLabel("VM notes")).toBeVisible();
});
test("create and test a destination in the central copy scheduler, then open the same schedule under VM Automation", async ({
  page,
}) => {
  let dest = "";
  const probes: any[] = [];
  let saved: any;
  await page.route("**/api.php*", async (route) => {
    const req = route.request();
    if (req.method() === "POST") {
      const body = JSON.parse(
        new URLSearchParams(req.postData() || "").get("payload") || "{}",
      );
      if (
        new URL(req.url()).searchParams.get("resource") === "backup-target-test"
      ) {
        expect(req.headers()["x-advanced-vm-csrf"]).toBe("fixture-token");
        probes.push(body);
        return route.fulfill({ json: { verified: true } });
      }
      if (body.action === "settings.apply") {
        saved = { ...body.settings, revision: "changed" };
        return route.fulfill({ json: { changed: true } });
      }
    } else if (new URL(req.url()).searchParams.get("resource") === "settings") {
      return route.fulfill({
        json: saved || {
          revision: "settings-1",
          version: 1,
          enabled: true,
          allowChanges: true,
          stateDirectory: "/mnt/cache/state",
          backupDirectory: "/mnt/cache/backups",
          backupTargets: [],
          monitoring: false,
          organization: {},
        },
      });
    }
    return route.fallback();
  });
  await page.reload();
  const nav = page.getByRole("navigation", { name: "Advanced VM navigation" });
  await nav.getByRole("button", { name: "Backup center", exact: true }).click();
  await page
    .getByRole("button", { name: "Backup scheduler", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Scheduled external copies", exact: true })
    .click();
  await page.getByLabel("Virtual machine", { exact: true }).selectOption(uuid);
  await page.getByLabel("Enable this copy schedule").check();
  await page.getByLabel("Copy time").fill("07:15");
  const testTarget = page.getByRole("button", {
    name: "Test destination",
    exact: true,
  });
  await expect(testTarget).toBeDisabled();
  await page
    .getByRole("button", { name: "Add destination", exact: true })
    .click();
  await page.getByLabel("Destination connection").selectOption("s3");
  await expect(page.getByLabel("S3 bucket")).toBeVisible();
  await page.getByLabel("Destination connection").selectOption("peer");
  await expect(page.getByLabel("Pinned Ed25519 host public key")).toBeVisible();
  await page.getByLabel("Destination connection").selectOption("nas");
  await page.getByLabel("Destination name").fill("Test NAS");
  await page.getByLabel("NAS backup directory").fill("/mnt/remotes/test");
  await page
    .getByRole("button", { name: "Save destination", exact: true })
    .click();
  await expect(
    page.getByLabel("Copy destination").locator("option:checked"),
  ).toHaveText("Test NAS");
  expect(saved.copySchedules).toBeUndefined();
  dest = saved.backupTargets[0].id;
  expect(dest).toMatch(/^[a-f0-9]{32}$/);
  await expect(page.getByLabel("Copy time")).toHaveValue("07:15");
  await testTarget.click();
  await expect(
    page.getByText("Destination write and read-back verified.", {
      exact: true,
    }),
  ).toBeVisible();
  expect(probes).toEqual([
    { kind: "copy-external", target: dest, revision: "changed" },
  ]);
  await page.getByRole("button", { name: "Save copy schedule" }).click();
  await expect.poll(() => saved?.copySchedules?.[0]?.destination).toBe(dest);
  await nav.getByRole("button", { name: "Virtual machines", exact: true }).click();
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("navigation", { name: "VM sections" })
    .getByRole("button", { name: "Automation", exact: true })
    .click();
  await page.getByRole("button", { name: /Scheduled external copy/ }).click();
  await expect(page.getByLabel("Copy time")).toHaveValue("07:15");
  await expect(
    page.getByLabel("Copy destination").locator("option:checked"),
  ).toHaveText("Test NAS");
  await testTarget.click();
  await expect(
    page.getByText("Destination write and read-back verified.", {
      exact: true,
    }),
  ).toBeVisible();
  expect(probes).toHaveLength(2);
  await page
    .getByRole("button", { name: "Edit selected destination", exact: true })
    .click();
  await page.getByLabel("Destination name").fill("Draft change");
  await expect(testTarget).toBeDisabled();
});

test("stopped platform, NUMA and complete GPU group previews use the selected VM", async ({
  page,
}) => {
  const vm = {
    uuid,
    name: "Platform fixture",
    state: "shut off",
    revision: "platform",
    saved: { ...definition, nvram: "", maxVcpus: 4 },
    capabilities: {},
  };
  const host = {
    ...hardwareFixture,
    pci: hardwareFixture.pci.map((p) => ({ ...p, driver: "vfio-pci" })),
  };
  await page.route("**/api.php?resource=vms", (r) => r.fulfill({ json: [vm] }));
  await page.route("**/api.php?resource=hardware", (r) =>
    r.fulfill({ json: host }),
  );
  await page.route("**/api.php?resource=settings", (r) =>
    r.fulfill({
      json: {
        revision: "one",
        enabled: true,
        allowChanges: true,
        stateDirectory: "/mnt/test/state",
        organization: {},
        monitoring: false,
      },
    }),
  );
  const requested: Record<string, string>[] = [];
  await page.route("**/api.php", (r) => {
    const body = JSON.parse(
      new URLSearchParams(r.request().postData() || "").get("payload")!,
    );
    expect(body.action).toBe("plan");
    requested.push(body.change);
    return r.fulfill({
      json: {
        id: "platform-review",
        expires: new Date(Date.now() + 60000).toISOString(),
        change: body.change,
      },
    });
  });
  await page.reload();
  await page.getByRole("button", { name: vm.name, exact: true }).click();
  await page.getByRole("button", { name: "Hardware", exact: true }).click();
  const nav = page.getByRole("navigation", { name: "Hardware sections" });
  await nav.getByRole("button", { name: /^Machine and firmware/ }).click();
  await page.getByLabel("Platform profile").selectOption("tpm-crb");
  await page
    .getByRole("button", { name: "Review platform preparation" })
    .click();
  await expect(
    page.getByRole("button", { name: "Save platform profile" }),
  ).toBeVisible();
  await nav.getByRole("button", { name: /^Memory/ }).click();
  await openComponentSettings(page, "Guest NUMA topology");
  await page.getByRole("button", { name: "Add cell" }).click();
  await page
    .getByRole("button", { name: "Review guest NUMA topology" })
    .click();
  await expect(
    page.getByRole("button", { name: "Save guest NUMA topology" }),
  ).toBeVisible();
  await nav.getByRole("button", { name: /^PCI devices/ }).click();
  await page.getByRole("button", { name: "Review GPU assignment" }).click();
  await expect(
    page.getByRole("button", { name: "Assign GPU group" }),
  ).toBeVisible();
  expect(requested).toEqual([
    {
      kind: "platform.prepare",
      mode: "config",
      vmId: uuid,
      target: "",
      value: "tpm-crb",
    },
    {
      kind: "numa.layout",
      mode: "config",
      vmId: uuid,
      target: "",
      value: JSON.stringify([{ cpus: "0-3", memoryMiB: 8192 }]),
    },
    {
      kind: "pci.group",
      mode: "config",
      vmId: uuid,
      target: "0000:03:00.0,0000:03:00.1",
      value: "attach",
    },
  ]);
});

test("source VM protection links keep local sets, remote copies and restore boots separate", async ({
  page,
}) => {
  const set = (id: string, created: string, copySource?: string) => ({
    id: id.repeat(32),
    vmId: uuid,
    vmName: "Home services",
    created,
    copySource,
    status: "completed",
    mode: "stopped-full",
    consistency: "shutdown",
  });
  const local = set("b", "2026-10-01T05:00:00Z"),
    received = set("a", "2026-11-10T12:00:00Z", "sender");
  const copyID = "c".repeat(32),
    restoreID = "d".repeat(32);
  const evidence = {
    [uuid]: {
      copy: { jobId: copyID, setId: local.id, at: "2026-10-02T05:00:00Z" },
      restore: {
        jobId: restoreID,
        setId: local.id,
        at: "2026-10-03T05:00:00Z",
      },
    },
  };
  await page.route("**/api.php*", async (route) => {
    const q = new URL(route.request().url()).searchParams;
    if (q.get("resource") === "protection-evidence")
      return route.fulfill({ json: evidence });
    if (q.get("resource") === "backups")
      return route.fulfill({
        json: {
          configured: true,
          vmId: q.get("vmId") || undefined,
          directory: "/mnt/cache/backups",
          sets: [received, local],
        },
      });
    return route.fallback();
  });
  const nav = page.getByRole("navigation", { name: "Advanced VM navigation" });
  await nav.getByRole("button", { name: "Backup center", exact: true }).click();
  const coverage = page.locator(".avm-coverage-table");
  const row = coverage.getByRole("row").filter({ hasText: "Home services" });
  for (const title of [
    "Latest local backup",
    "Last verified external copy",
    "Last successful restore test",
  ])
    await expect(
      coverage.getByRole("columnheader", { name: title }),
    ).toBeVisible();
  await expect(row.getByRole("button")).toHaveCount(4);
  const dates = await row.getByRole("button").allTextContents();
  const expected = await page.evaluate(
    (timestamps) =>
      timestamps.map((value) =>
        new Date(value).toLocaleString(undefined, {
          year: "numeric",
          month: "short",
          day: "numeric",
          hour: "numeric",
          minute: "2-digit",
          timeZoneName: "short",
        }),
      ),
    [local.created, evidence[uuid].copy.at, evidence[uuid].restore.at],
  );
  expect(dates.slice(1)).toEqual(expected);
  await row.getByRole("button").nth(1).click();
  await expect(page.getByRole("article")).toContainText(local.id);
  await page
    .getByRole("button", { name: "Open VM backups", exact: true })
    .click();
  await expect(coverage.getByRole("button")).toHaveCount(3);
  expect(await coverage.getByRole("button").allTextContents()).toEqual(
    dates.slice(1),
  );
  const request = page.waitForRequest(
    (req) => new URL(req.url()).searchParams.get("taskId") === restoreID,
  );
  await coverage.getByRole("button").last().click();
  await expect(
    page
      .getByRole("navigation", { name: "VM sections" })
      .getByRole("button", { name: "Activity" }),
  ).toHaveAttribute("aria-current", /page|true/);
  await request;
});

test("VM copy scheduler saves S3 credentials separately and reports a failed read-back inline", async ({
  page,
}) => {
  let settings: any = {
    revision: "before",
    enabled: true,
    allowChanges: true,
    monitoring: false,
    organization: {},
    stateDirectory: "/mnt/test/state",
    backupDirectory: "/mnt/test/backups",
  };
  let attempts = 0,
    credentialRevision = "";
  await page.route("**/api.php*", async (route) => {
    const req = route.request(),
      resource = new URL(req.url()).searchParams.get("resource");
    if (req.method() === "POST") {
      const payload = JSON.parse(
        new URLSearchParams(req.postData() || "").get("payload")!,
      );
      if (payload.action === "settings.apply") {
        expect(payload.revision).toBe("before");
        expect(JSON.stringify(payload.settings)).not.toContain("secretKey");
        expect(payload.settings.copySchedules).toBeUndefined();
        settings = { ...payload.settings, revision: "after" };
        return route.fulfill({ json: { changed: true } });
      }
      if (payload.action === "backup-target.credentials") {
        expect(payload.targetId).toBe(settings.backupTargets[0].id);
        credentialRevision = payload.credentials.targetRevision;
        return route.fulfill({ json: { changed: true } });
      }
      if (resource === "backup-target-test") {
        expect(payload).toEqual({
          kind: "copy-external",
          target: settings.backupTargets[0].id,
          revision: "after",
        });
        attempts++;
        return route.fulfill({
          status: 409,
          json: { error: "Destination conditional-write verification failed." },
        });
      }
    }
    if (resource === "settings") return route.fulfill({ json: settings });
    if (resource === "backup-targets")
      return route.fulfill({
        json: (settings.backupTargets || []).map((t: any) => ({
          id: t.id,
          revision: "saved-endpoint",
          credentialsConfigured: !!credentialRevision,
        })),
      });
    return route.fallback();
  });
  await openInventory(page);
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("navigation", { name: "VM sections" })
    .getByRole("button", { name: "Automation" })
    .click();
  await page.getByRole("button", { name: /Scheduled external copy/ }).click();
  await page
    .getByRole("button", { name: "Add destination", exact: true })
    .click();
  await page.getByLabel("Destination connection").selectOption("s3");
  await page.getByLabel("Destination name").fill("Bucket test");
  await page.getByLabel("S3 endpoint").fill("https://bucket.example.test");
  await page.getByLabel("S3 bucket").fill("test-backups");
  await page
    .getByRole("button", { name: "Save destination", exact: true })
    .click();
  await expect(
    page.getByLabel("Copy destination").locator("option:checked"),
  ).toHaveText("Bucket test");
  await page
    .locator("summary")
    .filter({ hasText: /^S3 credentials$/ })
    .click();
  await page.getByLabel("Access key ID", { exact: true }).fill("fixture");
  await page.getByLabel("Secret access key").fill("fixture-secret");
  await page.getByRole("button", { name: "Save S3 credentials" }).click();
  await expect(
    page.getByText("Credentials saved on the state pool.", { exact: true }),
  ).toBeVisible();
  expect(credentialRevision).toBe("saved-endpoint");
  await expect(page.getByLabel("Secret access key")).toHaveValue("");
  expect(attempts).toBe(0);
  await page.getByRole("button", { name: "Test destination" }).click();
  await expect(
    page.getByText("Destination conditional-write verification failed.", {
      exact: true,
    }),
  ).toBeVisible();
  expect(attempts).toBe(1);
});

test("central and VM restore schedules share settings and overdue evidence", async ({
  page,
}) => {
  const target = "c".repeat(32);
  let status = {
    vmId: uuid,
    overdueSince: "2026-11-19T04:00:00Z",
    deadline: "2026-11-19T04:00:00Z",
    lastSuccess: "",
  };
  let settings: any = {
    version: 1,
    revision: "r1",
    enabled: true,
    allowChanges: true,
    notifications: true,
    monitoring: false,
    organization: {},
    stateDirectory: "/mnt/cache/state",
    restoreDirectory: "/mnt/cache/restore",
    backupTargets: [
      { id: target, name: "UpCloud test", kind: "s3" },
      { id: "b".repeat(32), name: "Local share", kind: "nas" },
    ],
  };
  await page.route("**/api.php*", async (route) => {
    const req = route.request(),
      resource = new URL(req.url()).searchParams.get("resource");
    if (req.method() === "POST") {
      const body = JSON.parse(
        new URLSearchParams(req.postData() || "").get("payload") || "{}",
      );
      if (body.action === "settings.apply") {
        settings = { ...body.settings, revision: settings.revision + "x" };
        return route.fulfill({ json: { changed: true } });
      }
    } else if (resource === "settings") {
      return route.fulfill({ json: settings });
    } else if (resource === "schedules") {
      return route.fulfill({
        json: {
          initialized: true,
          restoreHealth: [status],
          states: [
            { vmId: uuid, kind: "restore", next: "2026-11-20T03:00:00Z" },
          ],
          runs: [],
        },
      });
    }
    return route.fallback();
  });
  await page.reload();
  const nav = page.getByRole("navigation", { name: "Advanced VM navigation" });
  const central = async () => {
    await nav.getByRole("button", { name: "Backup center", exact: true }).click();
    await page
      .getByRole("button", { name: "Backup scheduler", exact: true })
      .click();
    await page
      .getByRole("button", { name: /^Scheduled restore tests/ })
      .click();
    await page
      .getByLabel("Virtual machine", { exact: true })
      .selectOption(uuid);
  };
  await central();
  await expect(
    page.getByLabel("External backup source").locator("option"),
  ).toHaveCount(1);
  await page.getByLabel("Enable this restore test schedule").check();
  await page.getByLabel("Restore test time").fill("02:17");
  await page.getByLabel("Maximum backup age in days").fill("9");
  await page.getByLabel("Verification window in minutes").fill("75");
  await page.getByLabel("Guest verification").selectOption("windows-secure");
  await page
    .getByRole("button", { name: "Save restore test schedule" })
    .click();
  await expect
    .poll(() => settings.restoreTestSchedules?.[0])
    .toMatchObject({
      vmId: uuid,
      destination: target,
      windowMinutes: 75,
      maxAgeDays: 9,
      time: "02:17",
      check: "windows-secure",
    });
  await expect(page.getByText(/Restore test overdue since/)).toBeVisible();
  await nav.getByRole("button", { name: "Virtual machines", exact: true }).click();
  await page
    .getByRole("button", { name: "Home services", exact: true })
    .click();
  await page
    .getByRole("navigation", { name: "VM sections" })
    .getByRole("button", { name: "Automation", exact: true })
    .click();
  await page.getByRole("button", { name: /^Scheduled restore tests/ }).click();
  await expect(page.getByLabel("Verification window in minutes")).toHaveValue(
    "75",
  );
  await expect(page.getByText(/Restore test overdue since/)).toBeVisible();
  status = {
    vmId: uuid,
    overdueSince: "",
    deadline: "",
    lastSuccess: "2026-11-20T03:47:30Z",
  };
  await page.getByLabel("Verification window in minutes").fill("90");
  await page
    .getByRole("button", { name: "Save restore test schedule" })
    .click();
  await central();
  await expect(page.getByLabel("Verification window in minutes")).toHaveValue(
    "90",
  );
  await expect(
    page.getByText(/Last successful scheduled restore/),
  ).toBeVisible();
  await expect(page.getByText(/Restore test overdue since/)).toHaveCount(0);
  await page
    .getByRole("button", { name: "Remove restore test schedule" })
    .click();
  await expect.poll(() => settings.restoreTestSchedules?.length).toBe(0);
});

test("cloud task speed and ETA update without a journal transition", async ({page}) => {
  let consumed=1024, stalled=false;
  await page.route("**/api.php*", async route=>{
    if(new URL(route.request().url()).searchParams.get("resource")!=="tasks") return route.fallback();
    return route.fulfill({json:[{id:"d".repeat(32),state:"running",stage:"download",plan:{change:{vmId:uuid,kind:"backup.retrieve"}},
      transfer:{phase:"download",totalBytes:1048576,phaseBytes:consumed,receivedBytes:consumed,sentBytes:0,verifiedBytes:0,
        elapsedSeconds:5,bytesPerSecond:stalled?0:65536,remainingSeconds:stalled?undefined:16}}]});
  });
  await page.reload();
  await page.getByRole("navigation",{name:"Advanced VM navigation"}).getByRole("button",{name:"Tasks",exact:true}).click();
  const bar=page.getByRole("progressbar",{name:"Retrieving backup parts"});
  await expect(bar).toHaveAttribute("value","1024");
  await expect(page.getByText("64 KiB/s",{exact:true})).toBeVisible();
  consumed=131072;stalled=true;
  await expect(bar).toHaveAttribute("value","131072",{timeout:12000});
  await expect(page.getByText("0 B/s",{exact:true})).toBeVisible();
  await expect(page.getByText("Time left in this phase").locator("xpath=following-sibling::dd[1]")).toHaveText("—");
  await page.getByRole("button",{name:"Virtual machines",exact:true}).first().click();
  await page.getByRole("button",{name:"Home services",exact:true}).click();
  await page.getByRole("navigation",{name:"VM sections"}).getByRole("button",{name:"Activity"}).click();
  await expect(bar).toHaveAttribute("value","131072");
});

test("an empty replacement host opens both setup routes from central backups", async ({page}) => {
  await page.route("**/api.php?resource=vms", route=>route.fulfill({json:[]}));
  await page.route("**/api.php?resource=backups", route=>route.fulfill({json:{configured:false,sets:[]}}));
  await page.reload();
  const nav=page.getByRole("navigation",{name:"Advanced VM navigation"});
  for (const [button, heading] of [["Open storage settings","Storage"],["Open destination settings","External backup destinations"]]) {
    await nav.getByRole("button",{name:"Backup center",exact:true}).click();
    await expect(page.getByRole("heading",{name:"Recover on a replacement host"})).toBeVisible();
    await page.getByRole("button",{name:button,exact:true}).click();
    await expect(page.getByRole("heading",{name:heading,exact:true}).first()).toBeVisible();
  }
});

test("overview follows RAM samples without moving the filter or reading per VM", async ({page}) => {
  const now = new Date("2026-11-21T10:00:00Z");
  await page.clock.install({time: now});
  let calls = 0, mode = "ok", historyReads = 0;
  await page.route("**/api.php*", async route => {
    const key = new URL(route.request().url()).searchParams.get("resource");
    if(key === "metric-range") historyReads++;
    if(key !== "overview-metrics") return route.fallback();
    calls++;
    if(mode === "down") return route.fulfill({status:503,json:{error:"offline"}});
    const at = now.getTime() + (calls-1)*60000;
    const observation = (millis:number,i:number)=>({at:new Date(millis).toISOString(),data:{
      [uuid]:{"state.state":1,"vcpu.current":2,"vcpu.time.sum":i*60000000000 + Math.max(0,i-1)*12000000000,
        "balloon.last-update":millis/1000,"balloon.available":4194304,"balloon.usable":2097152,
        "net.0.identity":9,"net.0.rx.bytes":i*61440,"net.0.tx.bytes":i*122880},
      other:{"state.state":1,"vcpu.current":6,"vcpu.time.sum":0}
    }});
    return route.fulfill({json:{enabled:true,sampleSeconds:60,samples:[observation(at-60000,calls-1),observation(at,calls)]}});
  });
  await page.reload();
  const panel=page.getByRole("region",{name:"VM workload"});
  await expect(panel).toContainText("12.5%");
  await expect(panel).toContainText("2.0 GiB");
  await expect(panel).toContainText("Received 1 KiB/s · Sent 2 KiB/s");
  await expect(panel).toContainText("Reporting VMs · 1 / 2");
  const row = page.getByRole("row").filter({has:page.getByRole("button",{name:"Home services",exact:true})});
  const stopped = page.getByRole("row").filter({hasText:"shut off"});
  await expect(row).toContainText("50.0%");
  await expect(row).toContainText("2.0 GiB");
  await expect(row).toContainText("Assigned 8.0 GiB");
  await expect(row).toContainText("1 KiB/s");
  await expect(row).toContainText("2 KiB/s");
  await expect(stopped).not.toContainText("%");
  await expect(stopped).toContainText("Assigned 8.0 GiB");
  const field=page.getByRole("searchbox",{name:"Search VMs or tags"});
  await field.fill("Home");
  const location=await field.boundingBox();
  const beforeTick = await row.elementHandle();
  const first=await panel.locator("header span").innerText();
  await page.clock.fastForward(61000);
  await expect(panel.locator("header span")).not.toHaveText(first);
  await expect(row).toContainText("60.0%");
  expect(await beforeTick!.evaluate(node => node.isConnected)).toBe(true);
  await expect(field).toBeFocused();
  await expect(field).toHaveValue("Home");
  const after=await field.boundingBox();
  expect(Math.abs(after!.y-location!.y)).toBeLessThanOrEqual(2);
  mode="down";
  await page.clock.fastForward(61000);
  await expect(panel).toContainText("Connection interrupted");
  await expect(panel).toContainText("15.0%");
  await expect(row).toContainText("60.0%");
  mode="ok";
  await page.clock.fastForward(61000);
  await expect(panel).toContainText("Last measured");
  await page.getByRole("navigation",{name:"Advanced VM navigation"}).getByRole("button",{name:"Settings"}).click();
  const left=calls;
  await page.clock.fastForward(180000);
  expect(calls).toBe(left);
  expect(historyReads).toBe(0);
});

test("inventory keeps keyboard focus on the same favorite after sorting in a narrow pane", async ({page}) => {
  await page.setViewportSize({width:360,height:740});
  const nav = page.getByRole("navigation",{name:"Advanced VM navigation"});
  const hostItems = nav.getByRole("button");
  const itemTops = await hostItems.evaluateAll(items => items.map(item => item.getBoundingClientRect().top));
  expect(new Set(itemTops).size).toBe(1);
  await nav.getByRole("button",{name:"Settings",exact:true}).click();
  await page.goBack();
  await expect(nav.getByRole("button",{name:"Virtual machines",exact:true})).toBeInViewport();
  const row = page.getByRole("row").filter({hasText:"Home services"});
  const favorite = row.getByRole("button",{name:/Toggle favorite/});
  await favorite.focus();
  await favorite.press("Space");
  await expect(favorite).toHaveAttribute("aria-pressed","true");
  await expect(favorite).toBeFocused();
  await expect(page.locator(".avm-inventory-table tbody tr").first()).toContainText("Home services");
  await expect(row.locator(".avm-inventory-mobile-label").filter({hasText:"Network traffic"})).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.getByRole("searchbox").fill("missing-vm");
  await expect(page.getByText("No matching virtual machines")).toBeVisible();
  await page.getByRole("searchbox").fill("");
  await expect(favorite).toHaveAttribute("aria-pressed","true");
});

test("disabled monitoring keeps assigned resources visible without polling statistics", async ({page}) => {
  let reads = 0;
  await page.clock.install();
  await page.route("**/api.php?resource=overview-metrics", route => {
    reads++;
    return route.fulfill({json:{enabled:false,samples:[]}});
  });
  await page.route("**/api.php?resource=settings", route => route.fulfill({
    json:{enabled:true,monitoring:false,organization:{},sampleSeconds:60}
  }));
  await page.reload();
  await expect(page.getByText("Monitoring disabled", {exact:true})).toBeVisible();
  await expect(page.getByRole("columnheader",{name:"Assigned memory"})).toBeVisible();
  const row = page.getByRole("row").filter({hasText:"Home services"});
  await expect(row).toContainText("8.0 GiB");
  await expect(page.getByRole("columnheader",{name:"Network traffic"})).toHaveCount(0);
  await page.clock.fastForward(120000);
  expect(reads).toBe(0);
});

test("a device bookmark survives history traversal and cannot select a replacement adapter", async ({page}) => {
  const oldMAC = definition.nics[0].mac;
  const secondMAC = "52:54:00:12:34:78";
  let removeSecond = false;
  let writes = 0;
  await page.route("**/api.php*", async route => {
    if (route.request().method() === "POST") writes++;
    if (new URL(route.request().url()).searchParams.get("resource") !== "vms") return route.fallback();
    const nics = [definition.nics[0]];
    if (!removeSecond) nics.push({...nics[0], mac:secondMAC});
    return route.fulfill({json:[{uuid,name:"Two adapters",state:"shut off",saved:{...definition,nics},capabilities:{}}]});
  });
  await openInventory(page);
  const search = page.getByRole("searchbox");
  await search.fill("Two");
  const vm = page.getByRole("button", {name:"Two adapters", exact:true});
  await vm.click();
  await page.getByRole("button", {name:"Network", exact:true}).click();
  const nic = (mac:string) => deviceMenu(page,"Network").locator('[data-section-key="nic:' + mac + '"]');
  await nic(secondMAC).click();
  const bookmark = page.url();
  await page.getByRole("button", {name:"Tasks",exact:true}).click();
  await page.goBack();
  await expect(nic(secondMAC)).toHaveAttribute("aria-current","true");
  await page.goBack();
  await expect(nic(oldMAC)).toHaveAttribute("aria-current","true");
  await page.goBack();
  await page.goBack();
  await expect(search).toHaveValue("Two");
  await expect(vm).toBeFocused();
  await page.goto(bookmark);
  await page.setViewportSize({width:360,height:740});
  await expect(page.getByRole("combobox",{name:"Network adapters"})).toHaveValue("nic:"+secondMAC);
  removeSecond = true;
  await page.reload();
  await expect(page.getByText("This device is no longer available. Select another device.")).toBeVisible();
  await expect(page.getByRole("button",{name:"Review network change"})).toHaveCount(0);
  expect(writes).toBe(0);
});

test("disk history rejects a replaced pool image, even when the target and VM name are reused", async ({page}) => {
  const fixture = JSON.parse(fs.readFileSync("tests/fixtures/unraid-7.3.4/resource-overview.json", "utf8"));
  const vm = fixture.vms.find((entry: {name:string}) => entry.name === "resource-beta");
  const pool = fixture.resources.resources.find((entry: {name:string}) => entry.name === "/mnt/data-pool");
  const row = pool.uses.find((entry: {vmId:string;kind:string}) => entry.vmId === vm.uuid && entry.kind === "disk");
  const other = fixture.vms.find((entry: {uuid:string}) => entry.uuid !== vm.uuid);
  other.name = vm.name;
  for (const resource of fixture.resources.resources)
    for (const use of resource.uses) if (use.vmId === other.uuid) use.vmName = vm.name;
  let writes = 0, failInventory = false;
  await page.route("**/api.php*", async route => {
    const req = route.request();
    if (req.method() !== "GET") { writes++; return route.abort(); }
    switch (new URL(req.url()).searchParams.get("resource")) {
      case "resource-overview": return route.fulfill({json:fixture.resources});
      case "vms": return failInventory ? route.fulfill({status:503,json:{error:"offline"}}) : route.fulfill({json:fixture.vms});
      default: return route.fallback();
    }
  });
  await page.reload();
  await page.getByRole("button", {name:"Resources",exact:true}).click();
  const pick = page.getByRole("button", {name:/^\/mnt\/data-pool /});
  await pick.click();
  const link = page.locator(".avm-resource-vm").filter({has:page.getByText(vm.uuid, {exact:true})})
    .getByRole("button", {name:"Virtual disk · sda",exact:true});
  const chosen = page.locator('[data-section-key="disk:sda"]');
  await link.click();
  await expect(chosen).toHaveAttribute("aria-current","true");
  const diskURL = page.url();
  await page.goBack();
  await expect(pick).toHaveAttribute("aria-current","true");
  failInventory = true;
  await page.goForward();
  await expect(page.getByRole("button",{name:"Retry",exact:true})).toBeVisible();
  await expect(page.getByRole("heading",{name:"Grow disk",exact:true})).toHaveCount(0);
  vm.saved.disks[0].source = "/mnt/data-pool/replacement.qcow2";
  failInventory = false;
  await page.getByRole("button",{name:"Retry",exact:true}).click();
  await expect(page.getByText("This device is no longer available. Select another device.")).toBeVisible();
  await page.reload();
  await expect(page.getByText("This device is no longer available. Select another device.")).toBeVisible();
  expect(page.url()).toBe(diskURL);
  await page.goBack();
  await link.click();
  await expect(page.getByText("The device has changed. Refresh the resource overview.")).toBeVisible();
  row.source = vm.saved.disks[0].source;
  await page.getByRole("button",{name:"Refresh inventory"}).click();
  await expect(page.getByText(row.source,{exact:true})).toBeVisible();
  await link.click();
  await expect(chosen).toHaveAttribute("aria-current","true");
  await expect(page.locator(".avm-device-description")).toHaveText(row.source);
  expect(writes).toBe(0);
});

test("per-VM schedule history keeps the VM and schedule kind across saves and inventory changes", async ({page}) => {
  const second = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee";
  const target = "1".repeat(32);
  const owners = [uuid, second];
  let inventory = owners.map((id,i) => ({uuid:id,name:"Lab " + (i+1),state:"shut off",saved:definition,capabilities:{}}));
  const base = {enabled:false,time:"01:15",timezone:"UTC",weekdays:[2],destination:target};
  let settings: any = {enabled:true,allowChanges:true,monitoring:false,organization:{},revision:"rev1",
    stateDirectory:"/mnt/test/state",backupDirectory:"/mnt/test/backups",restoreDirectory:"/mnt/test/restores",
    backupTargets:[{kind:"s3",id:target,name:"UpCloud lab"}],
    snapshotSchedules:owners.map(vmId=>({vmId,enabled:false,time:"01:15",timezone:"UTC",weekdays:[2],capture:"snapshot",keep:3})),
    copySchedules:owners.map(vmId=>({...base,vmId,capture:"copy-external"})),
    restoreTestSchedules:owners.map(vmId=>({...base,vmId,capture:"restore-external",maxAgeDays:7,windowMinutes:60}))};
  const writes: string[] = [];
  await page.route("**/api.php*", async route => {
    const request = route.request();
    if (request.method() === "POST") {
      const body = JSON.parse(new URLSearchParams(request.postData()!).get("payload")!);
      expect(body.action).toBe("settings.apply");
      expect(body.revision).toBe(settings.revision);
      writes.push(body.action);
      settings = {...body.settings, revision:"rev" + (writes.length+1)};
      return route.fulfill({json:{changed:true}});
    }
    const resource = new URL(request.url()).searchParams.get("resource");
    if (resource === "vms") return route.fulfill({json:inventory});
    if (resource === "settings") return route.fulfill({json:settings});
    return route.fallback();
  });
  const button = (name: string) => page.getByRole("button",{name,exact:true});
  const picker = page.getByLabel("Virtual machine",{exact:true});
  await page.reload();
  await button("Backup center").click();
  await button("Backup scheduler").click();
  for (const [category, section, item, label, save, stored] of [
    ["Scheduled external copies","copies","copy","Copy time","Save copy schedule","copySchedules"],
    ["Scheduled restore tests","restore-tests","restore-test","Restore test time","Save restore test schedule","restoreTestSchedules"],
    ["Snapshot schedules","snapshots","snapshot","Snapshot time","Save snapshot policy","snapshotSchedules"],
  ]) {
    await button(category).click();
    await expect(picker).toHaveValue(uuid);
    const firstRoute = page.url();
    await picker.selectOption(second);
    const readHash = (url: URL) => decodeURIComponent(url.hash);
    await expect(page).toHaveURL(url=>readHash(url)==="#avm/backups/scheduler:"+section+":"+second);
    const central = page.url();
    await page.goBack(); await expect(page).toHaveURL(firstRoute); await expect(picker).toHaveValue(uuid);
    await page.goForward(); await expect(picker).toHaveValue(second);
    await button("Open VM schedule").click();
    await expect(page).toHaveURL(url=>readHash(url)==="#avm/vm/"+second+"/automation/"+item);
    const local = page.url();
    await expect(page.getByRole("heading",{name:"Lab 2",exact:true})).toBeVisible();
    await page.getByLabel(label,{exact:true}).fill("04:25");
    if (item === "snapshot") await page.getByLabel("Managed snapshots to keep").fill("5");
    await button(save).click();
    await expect(page.getByRole("status").filter({hasText:"Settings saved"})).toBeVisible();
    await expect(button(save)).toBeFocused(); await expect(page).toHaveURL(local);
    await page.goBack(); await expect(page).toHaveURL(central);
    await expect(picker).toHaveValue(second); await expect(page.getByLabel(label)).toHaveValue("04:25");
    if (item === "snapshot") await expect(page.getByLabel("Managed snapshots to keep")).toHaveValue("5");
    await expect(button("Open VM schedule")).toBeFocused();
    await page.goForward(); await expect(page).toHaveURL(local);
    await expect(page.getByLabel(label)).toHaveValue("04:25");
    await button("Open in backup scheduler").click();
    await expect(page).toHaveURL(central); await page.getByLabel(label).fill("05:32");
    await button(save).click(); await expect(button(save)).toBeFocused();
    await expect.poll(()=>settings[stored][1].time).toBe("05:32");
    expect(settings[stored].map((r:any)=>r.vmId)).toEqual(owners);
    expect(settings[stored][0].time).toBe("01:15");
    await page.goBack(); await expect(page).toHaveURL(local);
    await expect(page.getByLabel(label)).toHaveValue("05:32");
    await page.goForward(); await expect(page).toHaveURL(central);
    await page.reload(); await expect(picker).toHaveValue(second);
    await expect(page.getByLabel(label)).toHaveValue("05:32");
  }
  inventory = inventory.filter(v=>v.uuid!==second);
  await page.goBack();
  await expect(picker).toHaveValue(second);
  await expect(picker.locator("option:checked")).toContainText("VM unavailable");
  await expect(button("Save snapshot policy")).toHaveCount(0);
  await expect(button("Open VM schedule")).toHaveCount(0);
  await picker.selectOption(uuid); await expect(page.getByLabel("Snapshot time")).toHaveValue("01:15");
  await page.goto(new URL("#avm/vm/"+second+"/automation/restore-test",page.url()).href);
  await expect(picker).toHaveValue(second);
  await expect(picker.locator("option:checked")).toContainText("VM unavailable");
  await expect(button("Save restore test schedule")).toHaveCount(0);
  expect(writes).toHaveLength(6);
});

test("snapshot timeline restores the selected source and fails closed on a stale bookmark", async ({ page }) => {
  const name = "Release / vóór #2";
  const common = {name, created:"2026-11-20T10:00:00Z", recognized:true, capture:"disk_only", files:[], warnings:[]};
  const native = {...common, source:"native", id:"native-release", description:"Native record"};
  const libvirt = {...common, source:"libvirt", id:"libvirt-release", description:"Libvirt record"};
  let entries = [native, libvirt];
  let responseOwner = uuid;
  let reads = 0;
  let writes = 0;
  await page.route("**/api.php*", async route => {
    const request = route.request();
    if (request.method() === "POST") writes++;
    const params = new URL(request.url()).searchParams;
    if (params.get("resource") !== "snapshots") return route.fallback();
    expect(params.get("vmId")).toBe(uuid);
    reads++;
    return route.fulfill({json:{vmId:responseOwner, complete:true, writable:true, warnings:[], entries}});
  });
  const rail = page.getByRole("navigation",{name:"Snapshot timeline"});
  const selected = rail.locator('[aria-current="true"]');
  const detail = page.getByRole("article");
  await page.getByRole("button",{name:"Home services",exact:true}).click();
  await page.getByRole("button",{name:"Snapshots",exact:true}).click();
  await expect(detail).toContainText("Native record");
  const nativeURL = page.url();
  const initialReads = reads;
  await rail.getByRole("button",{name:/Libvirt metadata/}).click();
  await expect(detail).toContainText("Libvirt record");
  const libvirtURL = page.url();
  expect(libvirtURL).not.toBe(nativeURL);
  expect(reads).toBe(initialReads);

  entries = [libvirt,native];
  await page.goBack();
  await expect(page).toHaveURL(nativeURL);
  await expect(selected).toContainText("Unraid catalogue");
  await expect(detail).toContainText("Native record");
  await page.goForward();
  await expect(page).toHaveURL(libvirtURL);
  await expect(selected).toContainText("Libvirt metadata");
  await expect(detail).toContainText("Libvirt record");
  await page.reload();
  await expect(detail).toContainText("Libvirt record");

  const refresh = page.getByRole("button",{name:"Refresh snapshot timeline"});
  const missing = page.getByRole("heading",{name:"Selected snapshot unavailable"});
  entries = [native, {...libvirt, created:"2026-11-21T12:00:00Z", description:"Replacement record"}];
  await refresh.click(); await expect(missing).toBeVisible();
  await expect(page).toHaveURL(libvirtURL);
  await expect(selected).toContainText("Selected snapshot unavailable");
  await expect(detail).toHaveCount(0);
  await expect(page.getByRole("button",{name:/Review snapshot (restore|removal)/})).toHaveCount(0);
  entries = [];
  await page.reload(); await expect(missing).toBeVisible(); await expect(page).toHaveURL(libvirtURL);
  entries = [native,libvirt];
  responseOwner = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee";
  await refresh.click();
  await expect(page.getByText("Snapshot response belongs to another VM.")).toBeVisible();
  await expect(missing).toBeVisible();
  responseOwner = uuid;
  await refresh.click(); await expect(detail).toContainText("Libvirt record");
  await expect(page).toHaveURL(libvirtURL);
  expect(writes).toBe(0);
});

test("Tasks and VM Activity preserve the exact journal ID across scopes, history and reload", async ({page}) => {
  const other = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee";
  const job = (id: string, vmId: string, message: string) => ({
    id:id.repeat(32), state:"succeeded", stage:"complete", message, plan:{change:{kind:"backup.complete",vmId}}
  });
  const first = job("a",uuid,"First backup"), second = job("b",uuid,"Second backup");
  const foreign = job("c",other,"Other VM backup"), archived = job("d",uuid,"Archived backup");
  const orphan = job("e","ffffffff-bbbb-cccc-dddd-eeeeeeeeeeee","Retired VM backup");
  const group = {...job("f",uuid,"Start dependency group"),plan:{change:{kind:"startup.start",vmId:uuid},before:{order:uuid+","+other.toUpperCase()}}};
  let jobs = [first,second,foreign,group,orphan];
  const writes: string[] = [], lookups: string[] = [];
  await page.route("**/api.php*", async route => {
    const req = route.request(), q = new URL(req.url()).searchParams;
    if (req.method() === "POST") writes.push(req.url());
    if (q.get("resource") === "tasks")
      return route.fulfill({json:jobs});
    if (q.get("resource") === "task-history") {
      const id = q.get("taskId");
      if (id) lookups.push((q.get("vmId") || "host")+"/"+id);
      // An incorrect VM membership or an unexpected ID must never open an unrelated task.
      return route.fulfill({json:{jobs:id === orphan.id ? [foreign] : [archived]}});
    }
    return route.fallback();
  });
  const host = page.getByRole("navigation",{name:"Host tasks"});
  const activity = page.getByRole("navigation",{name:"VM tasks"});
  const article = page.getByRole("article");
  const central = (id: string) => "#avm/tasks/"+id;
  const vmRoute = (id: string, owner=uuid) => "#avm/vm/"+owner+"/activity/"+id;
  const select = (menu: typeof host, id: string) => menu.locator('button[data-section-key="'+id+'"]').click();
  const verify = async (menu: typeof host, record: typeof first, hash: string) => {
    await expect(page).toHaveURL(url => url.hash === hash);
    await expect(menu.locator('button[aria-current="true"]')).toHaveAttribute("data-section-key",record.id);
    await expect(article.getByText(record.id,{exact:true})).toBeVisible();
    await expect(article).toContainText(record.message);
  };
  await openInventory(page);
  await page.getByRole("button",{name:"Tasks",exact:true}).click();
  await verify(host,first,central(first.id));
  await select(host,second.id); await verify(host,second,central(second.id));
  await article.getByRole("button",{name:"Open in VM Activity · Home services"}).click();
  await verify(activity,second,vmRoute(second.id));
  await select(activity,first.id); await verify(activity,first,vmRoute(first.id));
  jobs.reverse();
  await page.goBack(); await verify(activity,second,vmRoute(second.id));
  await page.goBack(); await verify(host,second,central(second.id));
  await page.reload(); await verify(host,second,central(second.id));
  await page.goForward(); await verify(activity,second,vmRoute(second.id));
  await page.reload(); await verify(activity,second,vmRoute(second.id));
  await article.getByRole("button",{name:"Open in Tasks"}).click();
  await verify(host,second,central(second.id));

  await page.getByRole("button",{name:"Browse task history"}).click();
  await verify(host,archived,central(archived.id));
  await page.reload(); await verify(host,archived,central(archived.id));
  await article.getByRole("button",{name:"Open in VM Activity · Home services"}).click();
  await verify(activity,archived,vmRoute(archived.id));
  await page.reload(); await verify(activity,archived,vmRoute(archived.id));
  expect(lookups).toContain("host/"+archived.id);
  expect(lookups).toContain(uuid+"/"+archived.id);
  await page.getByRole("button",{name:"Back to Tasks"}).click();
  await verify(host,archived,central(archived.id));
  await select(host,orphan.id); await expect(article.getByRole("button",{name:/Open in VM Activity/})).toHaveCount(0);
  await select(host,group.id);
  await expect(article.getByRole("button",{name:/Open in VM Activity/})).toHaveCount(2);
  await article.getByRole("button",{name:/Open in VM Activity.*img/}).click();
  await verify(activity,group,vmRoute(group.id,other));
  await page.goto(new URL(vmRoute(archived.id,other),page.url()).href);
  await expect(page.getByRole("heading",{name:"Task unavailable"})).toBeVisible();
  await expect(article).toHaveCount(0);
  jobs = jobs.filter(j => j.id !== orphan.id);
  await page.goto(new URL(central(orphan.id),page.url()).href);
  await expect(page.getByRole("heading",{name:"Task unavailable"})).toBeVisible();
  await expect(host.locator('button[aria-current="true"]')).toHaveAttribute("data-section-key",orphan.id);
  await expect(article).toHaveCount(0);
  expect(writes).toEqual([]);
});

test("task device links preserve their journal scope and reject reused or ambiguous devices", async ({page}) => {
  const mac = "52:54:00:12:34:AB", original = "/mnt/pool/second.qcow2";
  const disk = {...definition.disks[0], target:"vdb", source:original};
  const nic = {...definition.nics[0], mac, address:"0000:05:00.0"};
  let saved = {...definition, disks:[...definition.disks,disk], nics:[...definition.nics,nic]};
  let active = saved;
  const make = (n:number, kind:string, target:string, before:object, value="") => ({
    id:n.toString(16).repeat(32), state:"succeeded", stage:"complete", plan:{before,change:{kind,target,vmId:uuid,mode:"config",value}}
  });
  const grow = make(1,"disk.grow","vdb",{source:original});
  const link = make(2,"nic.source",mac.toLowerCase(),{});
  const legacy = make(3,"hardware.edit","disk:vdb",{});
  const unrelated = make(4,"backup.files.browse","vdb",{source:original});
  const removed = make(5,"nic.detach",mac,{});
  const moved = make(6,"disk.relocate","vdb",{source:"/mnt/old/image",destination:original});
  const tuning = make(7,"hardware.edit","nic:0000:05:00.0",{originalMAC:mac,resultMAC:mac});
  const jobs = [grow,link,legacy,unrelated,removed,moved,tuning], writes:string[]=[];
  await page.route("**/api.php*", async route => {
    if (route.request().method() === "POST") writes.push(route.request().url());
    switch (new URL(route.request().url()).searchParams.get("resource")) {
      case "vms": return route.fulfill({json:[{uuid,name:"Task VM",state:"running",revision:"current",active,saved,capabilities:{}}]});
      case "tasks": return route.fulfill({json:jobs});
      default: return route.fallback();
    }
  });
  const button=(name:string)=>page.getByRole("button",{name,exact:true});
  const host=page.getByRole("navigation",{name:"Host tasks"});
  const article=page.getByRole("article");
  async function pick(id:string) {
    await host.locator('[data-section-key="'+id+'"]').click();
    await expect(article.getByText(id,{exact:true})).toBeVisible();
  }
  await openInventory(page); await button("Tasks").click(); await pick(grow.id);
  const hostURL=page.url();
  await button("Open disk").click();
  const diskRow=deviceMenu(page,"Storage").locator('button[data-section-key="disk:vdb"]');
  await expect(diskRow).toHaveAttribute("aria-current","true");
  await expect(page.locator(".avm-device-heading")).toContainText(original);
  await page.goBack(); await expect(page).toHaveURL(hostURL);
  await expect(article.getByText(grow.id,{exact:true})).toBeVisible();
  saved={...saved,disks:[definition.disks[0],{...disk,source:"/mnt/pool/replacement.qcow2"}]};active=saved;
  await page.goForward(); await expect(page.getByText("This device is no longer available. Select another device.",{exact:true})).toBeVisible();
  await expect(page.locator(".avm-device-heading")).toHaveCount(0);
  await button("Back to task").click(); await expect(page).toHaveURL(hostURL);
  await expect(button("Open disk")).toBeDisabled();
  await pick(legacy.id); await expect(article).toContainText("This task did not record enough information");
  await pick(unrelated.id); await expect(button("Open disk")).toHaveCount(0);
  await pick(removed.id); await expect(button("Open network adapter")).toBeDisabled();

  saved={...saved,disks:[...definition.disks,disk]};active=saved;
  await page.reload();await pick(moved.id);await button("Open disk").click();
  await expect(diskRow).toHaveAttribute("aria-current","true");await button("Back to task").click();
  await pick(link.id);await article.getByRole("button",{name:"Open in VM Activity · Task VM"}).click();
  await expect(page).toHaveURL(url => url.hash === "#avm/vm/"+uuid+"/activity/"+link.id);
  const vmURL=page.url();
  await article.getByRole("button",{name:"Open network adapter"}).click();
  const nicRow=deviceMenu(page,"Network").locator('button[data-section-key="nic:'+mac.toLowerCase()+'"]');
  await expect(nicRow).toHaveAttribute("aria-current","true");
  await page.goBack();await expect(page).toHaveURL(vmURL);
  await expect(article.getByText(link.id,{exact:true})).toBeVisible();
  await page.goForward();await expect(nicRow).toHaveAttribute("aria-current","true");
  await page.reload();await button("Back to task").click();await expect(page).toHaveURL(vmURL);
  await article.getByRole("button",{name:"Open in Tasks"}).click();
  await pick(tuning.id);await expect(button("Open network adapter")).toBeEnabled();
  await button("Open network adapter").click();await expect(nicRow).toHaveAttribute("aria-current","true");
  await page.goBack();await expect(article.getByText(tuning.id,{exact:true})).toBeVisible();
  saved={...saved,nics:[definition.nics[0],{...nic,address:"0000:04:00.0"}]};active=saved;
  await page.goForward();
  await expect(page.getByText("This device is no longer available. Select another device.",{exact:true})).toBeVisible();
  await expect(page.locator(".avm-device-heading")).toHaveCount(0);
  await page.goBack();await expect(article.getByText(tuning.id,{exact:true})).toBeVisible();
  // The click must also recheck a device replaced after the task panel was drawn.
  saved={...saved,nics:[definition.nics[0],nic]};active=saved;
  await page.reload();await expect(button("Open network adapter")).toBeEnabled();
  saved={...saved,nics:[definition.nics[0],{...nic,address:"0000:04:00.0"}]};active=saved;
  await button("Open network adapter").click();
  await expect(article.getByText(tuning.id,{exact:true})).toBeVisible();
  await expect(page.getByRole("status").filter({hasText:"cannot be uniquely identified"})).toBeVisible();
  saved={...saved,nics:[nic,{...nic,mac:mac.toLowerCase()}]};active=saved;
  await page.reload();await pick(link.id);await expect(button("Open network adapter")).toBeDisabled();
  saved={...saved,disks:[disk]};active={...active,disks:[{...disk,source:"/mnt/pool/different-live.qcow2"}]};
  await page.reload();await pick(grow.id);await expect(button("Open disk")).toBeDisabled();
  // libvirt inventories may encode an empty device list as null.
  saved={...saved,nics:null!,disks:null!};active=saved;
  await page.reload();await pick(grow.id);await expect(button("Open disk")).toBeDisabled();
  await pick(link.id);await expect(button("Open network adapter")).toBeDisabled();
  expect(writes).toEqual([]);
});

test("task links never select a replacement recovery point and can open an orphaned backup", async ({page}) => {
  const owner = {uuid,name:"Recovery link VM",state:"shut off",revision:"current",saved:definition,capabilities:{}};
  const orphan = "11111111-2222-3333-4444-555555555555";
  const set = "a".repeat(32), point = "b".repeat(32), staging = "c".repeat(32);
  const job = (n:number,kind:string,target:string,vmId=uuid,before:Record<string,string>={}) => ({
    id:n.toString(16).repeat(32),state:"succeeded",stage:"complete",plan:{
      id:"e".repeat(32),change:{kind,vmId,target},before,resources:["backup-set:/mnt/test/backups:"+set]
    }
  });
  const restore = job(1,"snapshot.restore","Baseline",uuid,{selectedID:point});
  const define = job(2,"restore.define",staging,orphan,{repository:"/mnt/test/backups"});
  const legacy = job(3,"snapshot.restore","Baseline");
  const prune = job(4,"snapshot.prune","Baseline",uuid,{checkpoint:JSON.stringify({UUID:uuid,Name:"Baseline",ID:point})});
  const jobs = [restore,define,legacy,prune];
  let currentPoint = point, hasSet = true;
  const writes:string[]=[];
  await page.route("**/api.php*", async route=>{
    if(route.request().method()==="POST") writes.push(route.request().url());
    const params=new URL(route.request().url()).searchParams;
    switch(params.get("resource")){
      case "vms": return route.fulfill({json:[owner]});
      case "tasks": return route.fulfill({json:jobs});
      case "snapshots": return route.fulfill({json:{vmId:uuid,vmRevision:"current",complete:true,writable:true,warnings:[],entries:[
        {id:"native-name",managedId:currentPoint,name:"Baseline",source:"native",created:"2026-11-21T09:00:00Z",recognized:true,files:[],warnings:[]}
      ]}});
      case "backups": return route.fulfill({json:{configured:true,directory:"/mnt/test/backups",sets:hasSet?[
        {id:set,mode:"stopped-full",vmId:orphan,vmName:"Former VM",status:"completed",storedBytes:10}
      ]:[]}});
      default:return route.fallback();
    }
  });
  const button=(name:string)=>page.getByRole("button",{name,exact:true});
  const pick=async(id:string)=>{
    await page.getByRole("navigation",{name:"Host tasks"}).locator('[data-section-key="'+id+'"]').click();
    await expect(page.getByRole("article").getByText(id,{exact:true})).toBeVisible();
  };
  await openInventory(page); await button("Tasks").click(); await pick(restore.id);
  await button("Open snapshot").click();
  await expect(page.getByRole("article").getByRole("heading",{name:"Baseline"})).toBeVisible();
  await expect(page).toHaveURL(url=>decodeURIComponent(url.hash).endsWith("/snapshot:managed:"+point));
  await page.goBack(); await expect(page.getByRole("article").getByText(restore.id,{exact:true})).toBeVisible();
  currentPoint="f".repeat(32);
  await page.goForward(); await expect(page.getByRole("heading",{name:"Selected snapshot unavailable"})).toBeVisible();
  await expect(page.getByRole("article").getByRole("heading",{name:"Baseline"})).toHaveCount(0);
  await button("Back to task").click();
  await pick(prune.id);
  await expect(page.getByText("This snapshot is no longer listed for this VM.",{exact:true})).toBeVisible();
  await expect(button("Open snapshot")).toBeDisabled();
  await pick(legacy.id);await expect(button("Open snapshot")).toBeDisabled();
  await pick(define.id);await button("Open local backup").click();
  await expect(page.getByText("Set ID · "+set,{exact:true})).toBeVisible();
  await expect(page).toHaveURL(url=>decodeURIComponent(url.hash)==="#avm/backups/set:"+set);
  await page.goBack();await expect(page.getByRole("article").getByText(define.id,{exact:true})).toBeVisible();
  hasSet=false;await page.goForward();await expect(page.getByRole("heading",{name:"Selected backup unavailable"})).toBeVisible();
  await button("Back to task").click();await expect(page.getByRole("article").getByText(define.id,{exact:true})).toBeVisible();
  expect(writes).toEqual([]);
});

test("an open snapshot distinguishes temporary read errors, removal and name reuse", async ({page}) => {
  const oldID = "1".repeat(32), newID = "2".repeat(32);
  let state: "present" | "error" | "incomplete" | "replaced" = "present";
  let reads = 0;
  await page.route("**/api.php*resource=snapshots*", route => {
    ++reads;
    if (state === "error") return route.fulfill({status:503,json:{error:"Snapshot service unavailable"}});
    const entry = {id:"native-id",managedId:state === "replaced" ? newID : oldID,
      name:"Checkpoint",source:"native",recognized:true,files:[],warnings:[]};
    return route.fulfill({json:{vmId:uuid,complete:state !== "incomplete",writable:true,
      observedAt:new Date().toISOString(),entries:state === "incomplete" ? [] : [entry],warnings:[]}});
  });
  await page.clock.install();
  await openInventory(page);
  const btn = (name:string) => page.getByRole("button",{name,exact:true});
  await btn("Home services").click();
  await btn("Snapshots").click();
  const detail = page.getByRole("article").getByRole("heading",{name:"Checkpoint",exact:true});
  await expect(detail).toBeVisible();
  const url = page.url();
  await page.getByText("Snapshot files and consistency",{exact:true}).click();
  const poll = async () => {
    const previous = reads;
    await page.clock.fastForward(11000);
    await expect.poll(()=>reads).toBeGreaterThan(previous);
  };
  await poll();
  await expect(page.getByText("Capture type",{exact:true})).toBeVisible();
  state = "error";
  await poll();
  const notVerified = page.getByText("The current snapshot inventory could not be verified.",{exact:true});
  const gone = page.getByText("This snapshot is no longer listed for this VM.",{exact:true});
  await expect(notVerified).toBeVisible();
  await expect(gone).toHaveCount(0);
  state = "incomplete";
  await poll();
  await expect(notVerified).toBeVisible();
  state = "present";
  await poll();
  await expect(detail).toBeVisible();
  state = "replaced";
  await poll();
  await expect(gone).toBeVisible();
  await expect(detail).toHaveCount(0);
  await expect(page).toHaveURL(url);
  await expect(page.getByRole("navigation",{name:"Snapshot timeline"}).locator('[aria-current="true"]'))
    .toHaveAttribute("data-section-key","snapshot:managed:"+oldID);
  await btn("Tasks").click();
  const countAtExit = reads;
  await page.clock.fastForward(30000);
  expect(reads).toBe(countAtExit);
});

test("open Tasks tracks a snapshot VM appearing and disappearing without losing the selected task", async ({page}) => {
  const newcomer = "11111111-1111-4111-8111-111111111111";
  const point = "a".repeat(32);
  const original = {id:"1".repeat(32),state:"succeeded",stage:"complete",
    plan:{id:"3".repeat(32),change:{kind:"vm.start",vmId:uuid}}};
  const snapshot = {id:"2".repeat(32),state:"succeeded",stage:"complete",
    plan:{id:point,change:{kind:"snapshot.create",vmId:newcomer,target:"Baseline"}}};
  let jobExists = false, registered = false, inventoryOffline = false;
  let fullReads = 0, idReads = 0, documents = 0;
  const writes: string[] = [];
  page.on("request", req => {
    if (req.resourceType() === "document") ++documents;
    if (req.method() !== "GET") writes.push(req.method());
  });
  await page.route("**/api.php*", route => {
    const query = new URL(route.request().url()).searchParams;
    switch (query.get("resource")) {
      case "settings": return route.fulfill({json:{enabled:true,monitoring:false,sampleSeconds:60,organization:{},stateDirectory:"/mnt/test/state"}});
      case "tasks": return route.fulfill({json: jobExists ? [snapshot,original] : [original]});
      case "vm-ids":
        ++idReads;
        return route.fulfill({json:registered ? [newcomer,uuid] : [uuid]});
      case "vms":
        ++fullReads;
        if (inventoryOffline) return route.fulfill({status:503,json:{error:"Inventory unavailable"}});
        return route.fulfill({json:(registered ? [uuid,newcomer] : [uuid]).map(id=>({
          uuid:id,name:id === newcomer ? "New snapshot VM" : "Control",state:"running",revision:"one",
          saved:definition,active:definition,capabilities:{}
        }))});
      case "snapshots":
        expect(query.get("vmId")).toBe(newcomer);
        return route.fulfill({json:{vmId:newcomer,complete:true,writable:true,warnings:[],entries:[
          {id:"native-point",managedId:point,name:"Baseline",source:"native",recognized:true,files:[],warnings:[]}
        ]}});
      default: return route.fallback();
    }
  });
  await page.clock.install();
  await openInventory(page);
  const loads = documents;
  const button = (name: string) => page.getByRole("button",{name,exact:true});
  const panel = page.getByRole("article");
  await button("Tasks").click();
  await expect(panel.getByText(original.id,{exact:true})).toBeVisible();
  await expect.poll(()=>idReads).toBeGreaterThan(0);
  await panel.getByText("Journal details").click();
  const detail = panel.locator("details[open]");
  const initialReads = fullReads;
  jobExists = true;
  await page.clock.fastForward(3500);
  const choice = page.getByRole("navigation",{name:"Host tasks"}).locator('[data-section-key="'+snapshot.id+'"]');
  await expect(choice).toBeVisible();
  await expect(detail).toBeVisible();
  expect(fullReads).toBe(initialReads);
  await choice.click();
  await expect(button("Open snapshot")).toBeDisabled();
  const taskURL = page.url();
  registered = true;
  inventoryOffline = true;
  await page.clock.fastForward(15000);
  await expect(page.getByText("Could not refresh the VM inventory.",{exact:true})).toBeVisible();
  await expect(panel.getByText(snapshot.id,{exact:true})).toBeVisible();
  inventoryOffline = false;
  await page.clock.fastForward(15000);
  await expect(button("Open snapshot")).toBeEnabled();
  await expect(panel.getByText("New snapshot VM",{exact:true})).toBeVisible();
  await expect(page).toHaveURL(taskURL);
  const afterDiscovery = fullReads;
  await panel.getByText("Journal details").click();
  const previousIDs = idReads;
  await page.clock.fastForward(15000);
  await expect.poll(()=>idReads).toBeGreaterThan(previousIDs);
  await expect(detail).toBeVisible();
  expect(fullReads).toBe(afterDiscovery);
  await button("Open snapshot").click();
  await expect(panel.getByRole("heading",{name:"Baseline",exact:true})).toBeVisible();
  await expect(page).toHaveURL(url=>decodeURIComponent(url.hash)==="#avm/vm/"+newcomer+"/snapshots/snapshot:managed:"+point);
  await page.goBack();
  await expect(choice).toHaveAttribute("aria-current","true");
  await expect(panel.getByText(snapshot.id,{exact:true})).toBeVisible();
  await expect(button("Open snapshot")).toBeEnabled();

  // The journal still contains the selected job after its VM is removed.
  registered = false;
  await page.clock.fastForward(15000);
  await expect(button("Open snapshot")).toBeDisabled();
  await expect(panel.getByText("This VM is no longer available.",{exact:true})).toBeVisible();
  await expect(choice).toHaveAttribute("aria-current","true");
  await expect(panel.getByText(snapshot.id,{exact:true})).toBeVisible();
  await expect(page).toHaveURL(taskURL);
  expect(documents).toBe(loads);
  expect(writes).toEqual([]);
});

test("an open snapshot task checks the recorded point while its VM stays registered", async ({page}) => {
  const original = "1".repeat(32), replacement = "2".repeat(32);
  const create = {id:"3".repeat(32), state:"succeeded", plan:{id:original,change:{vmId:uuid,kind:"snapshot.create",target:"Baseline"}}};
  const other = {id:"4".repeat(32), state:"succeeded", plan:{id:"5".repeat(32),change:{vmId:uuid,kind:"vm.start"}}};
  let availability: "present" | "absent" | "incomplete" | "error" | "wrongVM" | "replacement" = "present";
  let reads = 0;
  await page.route("**/api.php*", route => {
    const params = new URL(route.request().url()).searchParams;
    switch (params.get("resource")) {
      case "vm-ids": return route.fulfill({json:[uuid]});
      case "tasks": return route.fulfill({json:[other,create]});
      case "snapshots": {
        expect(params.get("vmId")).toBe(uuid);
        ++reads;
        if (availability === "error") return route.fulfill({status:503,json:{error:"Unavailable"}});
        const vmId = availability === "wrongVM" ? "ffffffff-ffff-4fff-8fff-ffffffffffff" : uuid;
        const managedId = availability === "replacement" ? replacement : original;
        const entries = availability === "incomplete" || availability === "absent" ? [] : [{name:"Baseline",managedId}];
        return route.fulfill({json:{vmId, complete:availability !== "incomplete", entries}});
      }
      default: return route.fallback();
    }
  });
  await page.clock.install();
  await openInventory(page);
  const button = (name:string) => page.getByRole("button",{name,exact:true});
  await button("Tasks").click();
  const nav = page.getByRole("navigation",{name:"Host tasks"});
  const choice = nav.locator('[data-section-key="'+create.id+'"]');
  await choice.click();
  const panel = page.getByRole("article");
  const action = button("Open snapshot");
  await expect(action).toBeEnabled();
  await panel.getByText("Journal details",{exact:true}).click();
  const url = page.url();
  const gone = panel.getByText("This snapshot is no longer listed for this VM.",{exact:true});
  const uncertain = panel.getByText("The current snapshot inventory could not be verified.",{exact:true});
  async function poll() {
    const before = reads;
    await page.clock.fastForward(11000);
    await expect.poll(()=>reads).toBeGreaterThan(before);
  }
  for (const fault of ["error","wrongVM","incomplete"] as const) {
    availability = fault;
    await poll();
    await expect(uncertain).toBeVisible();
    await expect(action).toBeDisabled();
    await expect(gone).toHaveCount(0);
  }
  availability = "present";
  await poll();
  await expect(action).toBeEnabled();
  for (const missing of ["absent","replacement"] as const) {
    availability = missing;
    await poll();
    await expect(action).toBeDisabled();
    await expect(gone).toBeVisible();
    await expect(panel.locator("details[open]")).toBeVisible();
    await expect(choice).toHaveAttribute("aria-current","true");
    await expect(page).toHaveURL(url);
  }
  await nav.locator('[data-section-key="'+other.id+'"]').click();
  const before = reads;
  await page.clock.fastForward(30000);
  expect(reads).toBe(before);
});

test("live guest reporting explains missing memory and fills the filtered row on the next sample", async ({page}) => {
  const epoch = new Date("2026-11-22T14:01:00Z");
  await page.clock.install({time: epoch});
  let period = 0, tick = 0, reading = "none";
  const mutations: string[] = [];
  await page.route("**/api.php*", async route => {
    const query = new URL(route.request().url()).searchParams;
    const key = query.get("resource");
    if (key === "settings") return route.fulfill({json:{enabled:true,allowChanges:true,stateDirectory:"/mnt/test/state",monitoring:true,sampleSeconds:10,organization:{}}});
    if (key === "vms") return route.fulfill({json:[{uuid,name:"Memory fixture",state:"running",saved:definition,
      active:{...definition,balloonModel:"virtio",memoryStatsPeriod:period}, capabilities:{"memory.reporting":{available:true,modes:["live"]}}}]});
    if (key === "overview-metrics") {
      const at = epoch.getTime() + tick * 10000;
      const fields = reading === "none" ? {} : {"balloon.last-update":at/1000 - (reading === "stale" ? 181 : 0),
        "balloon.available":4194304, ...(reading === "incomplete" ? {} : {"balloon.usable":reading === "zero" ? 4194304 : 3145728})};
      return route.fulfill({json:{enabled:true,sampleSeconds:10,samples:[{at:new Date(at).toISOString(),data:{
        [uuid]:{"state.state":1,"balloon.current":8388608,"balloon.rss":9999999,...fields}}}]}});
    }
    if (route.request().method() === "POST") {
      const b = JSON.parse(new URLSearchParams(route.request().postData()!).get("payload")!);
      mutations.push(b.action);
      if (b.action === "plan") {
        expect(b.change).toEqual({kind:"memory.reporting",mode:"live",vmId:uuid,value:"10",target:""});
        return route.fulfill({json:{id:"report-plan",change:b.change,expires:"2026-11-22T14:03:00Z",beforeScopes:{live:{value:"0"}}}});
      }
      expect(b).toEqual({action:"submit",planId:"report-plan",key:"report-plan"});
      period = 10;
      return route.fulfill({json:{id:"report-job"}});
    }
    if (key === "task-history" && query.get("taskId")==="report-job") {
      expect(query.get("vmId")).toBe(uuid);
      return route.fulfill({json:{jobs:[{id:"report-job",state:"succeeded",liveVerified:true}]}});
    }
    return route.fallback();
  });
  await page.reload();
  const filter=page.getByRole("searchbox",{name:"Search VMs or tags"});
  await filter.fill("Memory fixture");
  const row=page.getByRole("row").filter({has:page.getByRole("button",{name:"Memory fixture"})});
  await expect(row.locator(".avm-inventory-reading").nth(1)).toHaveText("8.0 GiB");
  const report=row.locator("summary");
  await expect(report).toHaveText("Guest memory used — · Reporting off");
  await report.click();
  await row.getByRole("button",{name:"Enable live reporting"}).click();
  await expect(row.getByRole("status")).toHaveText("Live reporting enabled.");
  await expect(report).toContainText("Waiting for the guest balloon driver");
  const original=await row.elementHandle();
  for (const [state, expected] of [["fresh","1.0 GiB"],["stale","Guest report expired"],["incomplete","Guest counters incomplete"],["zero","0 MiB"]]) {
    reading=state;
    tick++;
    await page.clock.fastForward(11000);
    await expect(report).toContainText(expected);
    await expect(filter).toHaveValue("Memory fixture");
  }
  expect(await original!.evaluate(node=>node.isConnected)).toBe(true);
  expect(mutations).toEqual(["plan","submit"]);
});

test("settings history preserves a draft and returns to the saved category on reload", async ({page}) => {
  await page.getByRole("button", {name:"Settings", exact:true}).click();
  const menu = page.getByRole("navigation", {name:"Settings sections"});
  await menu.getByRole("button", {name:"Monitoring", exact:true}).click();
  const monitoring = page.getByRole("checkbox", {name:"Collect local statistics"});
  await monitoring.uncheck();
  await menu.getByRole("button", {name:"General", exact:true}).click();
  await page.goBack();
  await expect(monitoring).not.toBeChecked();
  await page.goForward();
  await expect(menu.locator("[aria-current]")).toHaveAccessibleName("General");
  await page.goBack();
  await page.getByRole("button", {name:"Apply changes"}).click();
  await expect(page.locator(".avm-message")).toHaveText("Settings saved");
  await expect(page.locator(".avm-settings-pending")).toBeFocused();
  await page.reload();
  await expect(menu.locator("[aria-current]")).toHaveAccessibleName("Monitoring");
  await expect(monitoring).not.toBeChecked();
});

test("hardware history selects the same section in the desktop rail and compact picker", async ({page}) => {
  await page.getByRole("button", {name:"Home services", exact:true}).click();
  await page.getByRole("button", {name:"Edit memory", exact:true}).click();
  const menu = page.getByRole("navigation", {name:"Hardware sections"});
  await expect(page).toHaveURL(/hardware\/memory$/);
  await menu.locator('[data-section-key="Processor"]').click();
  await page.setViewportSize({width:320,height:760});
  const picker = menu.getByRole("combobox");
  await expect(picker).toHaveValue("Processor");
  await page.goBack();
  await expect(picker).toHaveValue("Memory");
  await page.reload();
  await expect(picker).toHaveValue("Memory");
  await page.goForward();
  await expect(picker).toHaveValue("Processor");
  await picker.selectOption("I/O threads");
  await expect(page).toHaveURL(/hardware\/i-o-threads$/);
});

test("VM summary isolates its readings and refreshes history under a focused inspection cursor", async ({page}) => {
  await page.clock.install();
  let generation = 0;
  const epoch = Date.now() - 600000;
  function point(i: number) {
    return {at:new Date(epoch+i*60000).toISOString(), data:{[uuid]:{
      "state.state":1, "cpu.time":15e9*i, "vcpu.current":1, "balloon.current":524288,
      "balloon.rss":262144, "net.0.identity":1, "net.0.rx.bytes":60*1024*i, "net.0.tx.bytes":120*1024*i,
    }, other:{"state.state":1,"vcpu.current":32,"cpu.time":1000e9*i,"balloon.rss":9000000}}};
  }
  await page.route("**/api.php?*resource=overview-metrics", route => route.fulfill({
    json:{enabled:true,sampleSeconds:60,samples:[point(generation),point(generation+1)]},
  }));
  await page.route("**/api.php?*resource=metric-range", route => route.fulfill({
    json:{bucketSeconds:60,start:new Date(epoch).toISOString(),end:new Date(epoch+600000).toISOString(),
      samples:[point(generation),point(generation+1)]},
  }));
  await page.getByRole("button",{name:"Home services",exact:true}).click();
  const cards = page.getByRole("region",{name:"Current usage"}).locator(".avm-usage-card");
  await expect(cards.nth(0).locator("strong")).toHaveText("25.0%");
  await expect(cards.nth(1).locator("strong")).toHaveText("256.0 MiB");
  await expect(cards.nth(2)).toContainText("Received 1 KiB/s");
  await expect(cards.nth(2)).toContainText("Sent 2 KiB/s");
  const slider = page.getByRole("slider",{name:"Inspect sample"});
  await slider.focus();
  await slider.press("Home");
  const anchor = await slider.getAttribute("aria-valuetext");
  const handle = await slider.elementHandle();
  generation++;
  await page.clock.fastForward(63000);
  await expect(slider).toHaveAttribute("max","2");
  await expect(slider).toHaveAttribute("aria-valuetext",anchor!);
  await expect(slider).toBeFocused();
  expect(await handle!.evaluate(el=>el.isConnected)).toBe(true);
});

test("saving CPU settings keeps the editor open and only links the submitted VM task", async ({page}) => {
  let vcpus=2, reads=0, submits=0;
  const sent = {vmId:uuid,kind:"cpu.assign",mode:"config",target:"",value:"4"};
  await page.route("**/api.php?resource=settings", r=>r.fulfill({json:{
    enabled:true,allowChanges:true,stateDirectory:"/mnt/pool/state",organization:{},
  }}));
  await page.route("**/api.php?resource=vms", r=>r.fulfill({json:[{
    uuid,name:"CPU fixture",state:"running",saved:{...definition,vcpus},active:{...definition,vcpus:2},
    revision:"cpu-"+vcpus,capabilities:{"cpu.assign":{available:true,modes:["config"]}},
  }]}));
  await page.route("**/api.php", r=>{
    const payload=JSON.parse(new URLSearchParams(r.request().postData()!).get("payload")!);
    if (payload.action==="plan") return r.fulfill({json:{
      id:"review",change:sent,before:{change:"2 → 4"},expires:new Date(Date.now()+120000).toISOString(),
    }});
    expect(payload).toMatchObject({action:"submit",planId:"review",key:"review"});
    submits++;
    return r.fulfill({json:{id:"3333333344444444aaaaaaaabbbbbbbb"}});
  });
  await page.route("**/api.php?*resource=task-history", r=>{
    const args=new URL(r.request().url()).searchParams;
    const job={id:"3333333344444444aaaaaaaabbbbbbbb",state:"succeeded",stage:"complete",plan:{change:sent},message:"Saved",savedVerified:true};
    if(args.get("taskId")==="3333333344444444aaaaaaaabbbbbbbb") {
      expect(args.get("vmId")).toBe(uuid);
      if(!reads++)return r.fulfill({json:{jobs:[{...job,state:"running",message:""}]}});
      vcpus=4;
    }
    return r.fulfill({json:{jobs:[job]}});
  });
  await openInventory(page);
  await page.getByRole("button",{name:"CPU fixture",exact:true}).click();
  await page.getByRole("button",{name:"Edit processors",exact:true}).click();
  await page.getByLabel("Assigned vCPUs").fill("4");
  await page.getByRole("button",{name:"Review processor change"}).click();
  await page.getByRole("button",{name:"Save processor settings"}).click();
  const result=page.locator(".avm-adapter-result");
  await expect(result.getByRole("status")).toHaveText("running");
  await expect(result.getByRole("status")).toHaveText("succeeded · Saved",{timeout:8000});
  await expect(page).toHaveURL(/hardware\/processor$/);
  await expect(page.getByLabel("Assigned vCPUs")).toHaveValue("4");
  await expect(page.getByRole("button",{name:"Review processor change"})).toBeDisabled();
  await result.getByRole("button",{name:"Open task"}).click();
  await expect(page).toHaveURL(/activity\/3333333344444444aaaaaaaabbbbbbbb$/);
  await page.goBack();
  await expect(page.getByLabel("Assigned vCPUs")).toHaveValue("4");
  expect(submits).toBe(1);
});

test("VM summary prioritizes a guest address, preserves its disclosure and opens the chosen devices", async ({page}) => {
  await page.clock.install();
  const disks=["vda","vdb","vdc","vdd"].map((target,index)=>({...definition.disks[0],target,
    source:"/mnt/cache/test/"+target+".qcow2",capacity:(index+1)*2**30}));
  const d={...definition,disks,hotplug:{agent:true},nics:[
    definition.nics[0],{...definition.nics[0],mac:"52:54:00:12:34:57",bridge:"bond0.20"},
  ]};
  await page.route("**/api.php?resource=vms",r=>r.fulfill({json:[{
    uuid,name:"Summary fixture",state:"running",saved:d,active:d,revision:"one",capabilities:{},
  }]}));
  let turn=0;
  await page.route("**/api.php?*resource=guest-details",r=>{
    ++turn;
    return r.fulfill({json:{hostname:"guest-lab",os:"Ubuntu",kernel:"6.1",reported:["hostname","os","interface"],
      interfaces:[{name:"docker0",addresses:["172.17.0.1/16"]},
        {name:"vethabcd",addresses:["fe80::a/64"]},
        {name:"eth0",addresses:["fe80::b/64",turn===1?"2001:db8::10/64":"2001:db8::11/64"]}]}});
  });
  await page.goto("/tests/fixtures/preview.html?summary-fixture#avm/vm/"+uuid+"/summary");
  const summary=page.locator(".avm-vm-summary");
  await expect(summary.locator(".avm-summary-address")).toContainText("2001:db8::10/64");
  const addresses=summary.locator(".avm-addresses");
  await expect(addresses.getByText("docker0")).toBeHidden();
  await addresses.locator("summary").press("Enter");
  await expect(addresses.getByText("docker0")).toBeVisible();
  await page.clock.fastForward(62000);
  await expect(summary.locator(".avm-summary-address")).toContainText("2001:db8::11/64");
  await expect(addresses.locator("summary")).toBeFocused();
  await expect(addresses.getByText("vethabcd")).toBeVisible();
  await expect(summary.getByRole("button",{name:/vdd/})).toHaveCount(0);
  await summary.locator("summary").filter({hasText:"More devices"}).click();
  await summary.getByRole("button",{name:/vdd/}).click();
  await expect(deviceMenu(page,"Storage").locator("button[aria-current]")).toHaveAttribute("data-section-key","disk:vdd");
  await page.goBack();
  await expect(summary.getByRole("button",{name:/vdd/})).toBeFocused();
  await summary.getByRole("button",{name:/bond0.20/}).click();
  await expect(deviceMenu(page,"Network").locator("button[aria-current]")).toHaveAttribute("data-section-key","nic:52:54:00:12:34:57");
  await page.goBack();
  await expect(summary.getByRole("button",{name:/bond0.20/})).toBeFocused();
  await page.goForward();
  await expect(deviceMenu(page,"Network").locator("button[aria-current]")).toHaveAttribute("data-section-key","nic:52:54:00:12:34:57");
});

test("resource navigation keeps the same selection when the plugin pane changes width", async ({page}) => {
  const resources = Array.from({length:24}, (_, n) => ({kind:"bridge", name:"br"+n, uses:[]}));
  await page.route("**/api.php?resource=resource-overview", route => route.fulfill({
    json:{at:"2026-11-22T12:00:00Z",resources,warnings:[]},
  }));
  await page.getByRole("button",{name:"Resources",exact:true}).click();
  const list = page.getByRole("navigation",{name:"Pools and network interfaces"});
  const bridge = list.getByRole("button",{name:/^br17 /});
  await bridge.click();
  await expect(bridge).toHaveAttribute("aria-current","true");
  const root = page.locator("#avm-root");
  await root.evaluate(node => node.style.width = "360px");
  const picker = list.getByRole("combobox");
  await expect(picker).toBeVisible();
  await expect(picker.locator("option:checked")).toContainText("br17 ");
  expect(await list.evaluate(node => node.clientHeight)).toBeLessThan(64);
  await picker.selectOption(JSON.stringify(["bridge","br7",0]));
  await expect(root.getByRole("heading",{name:"br7",exact:true})).toBeVisible();
  await root.evaluate(node => node.style.removeProperty("width"));
  await expect(list.getByRole("button",{name:/^br7 /})).toHaveAttribute("aria-current","true");
});

test("opening the current inventory or hardware section keeps the active filter or draft", async ({page}) => {
  await page.route("**/api.php?resource=settings", r => r.fulfill({json:{
    enabled:true,allowChanges:true,stateDirectory:"/mnt/pool/state",organization:{},
  }}));
  await page.route("**/api.php?resource=vms", r => r.fulfill({json:[{
    uuid,name:"Home services",state:"running",saved:definition,active:definition,
    revision:"one",capabilities:{"cpu.assign":{available:true,modes:["config"]}},
  }]}));
  await openInventory(page);
  const nav = page.getByRole("navigation",{name:"Advanced VM navigation"});
  const search = page.getByRole("searchbox");
  await search.fill("Home");
  await nav.getByRole("button",{name:"Virtual machines",exact:true}).click();
  await expect(search).toHaveValue("Home");
  await page.getByRole("button",{name:"Home services",exact:true}).click();
  await page.getByRole("button",{name:"Hardware",exact:true}).click();
  const current = page.locator('.avm-section-choice[aria-current="true"]');
  const input = page.getByLabel("Assigned vCPUs",{exact:true});
  await input.fill("2");
  await current.click();
  await expect(input).toHaveValue("2");
});

test("native table dimensions do not let a reading cover the next VM link", async ({page}) => {
  await page.setViewportSize({width:390,height:844});
  await page.addStyleTag({content:"td {height:26px;line-height:26px;white-space:nowrap}"});
  const root = page.locator("#avm-root");
  await root.evaluate(node => node.style.width = "290px");
  const rows = root.locator(".avm-inventory-table tbody tr");
  await expect(rows).toHaveCount(2);
  const fits = await rows.evaluateAll(all => all.every(row => {
    const bottom = row.getBoundingClientRect().bottom;
    return [...row.querySelectorAll("td, .avm-inventory-reading, summary, button")]
      .every(el => el.getBoundingClientRect().bottom <= bottom + 1);
  }));
  expect(fits).toBe(true);
  const target = page.getByRole("button",{name:"Home services",exact:true});
  await target.scrollIntoViewIfNeeded();
  expect(await target.evaluate(el => {
    const r = el.getBoundingClientRect();
    return el.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2));
  })).toBe(true);
  await target.click();
  await expect(page.getByRole("combobox",{name:"VM sections"})).toBeVisible();
});

for (const width of [390, 1440]) {
  test(`transfer sources stay interactive at ${width}px while files load`, async ({page}) => {
    await page.setViewportSize({width, height:844});
    const directory = "/mnt/test/transfer";
    let release!: () => void;
    const gate = new Promise<void>(resolve => {release = resolve;});
    let files = [{name:"debian.raw",format:"raw",label:"debian.raw",fileBytes:4096}];
    await page.route("**/api.php?resource=settings",r => r.fulfill({json:{
      enabled:true,allowChanges:true,organization:{},stateDirectory:"/mnt/test/state",
      instanceDirectory:"/mnt/test/instances",transferDirectory:directory,
    }}));
    await page.route("**/api.php?resource=transfers",async r => {
      await gate;
      return r.fulfill({json:{directory,entries:files}});
    });
    await page.getByRole("button",{name:"Import / Export",exact:true}).click();
    const section = page.locator(".avm-transfers");
    const sources = section.getByRole("navigation",{name:"Transfer sources"});
    const select = sources.getByRole("combobox");
    const pick = async (key:string) => {
      if (width === 390) await select.selectOption(key);
      else await sources.locator('button[data-section-key="'+key+'"]').click();
    };
    await expect(section.getByRole("heading",{name:"Import / Export"})).toBeVisible();
    await expect(section.getByRole("status")).toHaveText("Reading transfer inventory…");
    await pick("vm:"+uuid);
    const action = section.getByRole("button",{name:"Review export"});
    await expect(action).toBeVisible();
    const original = await action.elementHandle();
    const source = width === 390 ? select : sources.locator('[aria-current="true"]');
    await source.focus();
    release();
    await expect(section.getByRole("button",{name:"Refresh transfer inventory"})).toBeEnabled();
    await expect(source).toBeFocused();
    expect(await action.evaluate((node, previous) => node === previous,original)).toBe(true);
    await expect(section.getByRole("heading",{name:"Home services"})).toBeVisible();
    await pick("file:debian.raw");
    const name = section.getByLabel("New VM name",{exact:true});
    await name.fill("Restored guest");
    await page.goBack();
    await expect(section.getByRole("heading",{name:"Home services"})).toBeVisible();
    await page.goForward();
    await expect(name).toBeVisible();
    await page.reload();
    await expect(name).toBeVisible();
    expect(await section.evaluate(n => n.scrollWidth <= n.clientWidth + 1)).toBe(true);
    files = [];
    await section.getByRole("button",{name:"Refresh transfer inventory"}).click();
    await expect(section.getByText("The selected item is no longer in this inventory. Select another item.")).toBeVisible();
    await expect(sources.locator('[aria-current="true"]')).toHaveAttribute("data-section-key","file:debian.raw");
    await expect(name).toHaveCount(0);
  });
}

test("component pages keep their primary action open and retain a draft when a section closes",async ({page}) => {
  await enableChanges(page);
  await tuningVM(page);
  await page.setViewportSize({width:1280,height:800});
  const facts = page.locator(".avm-component-facts");
  const expanded = page.locator(".avm-setting-fold[open] > summary");
  for (const [area,title] of [["Hardware","Edit assigned processors"],["Disks","Grow disk"],["Network","Edit network connection"]]) {
    await page.getByRole("button",{name:area,exact:true}).click();
    await expect(expanded).toHaveText([title]);
    await expect(facts).toBeVisible();
  }
  await page.getByRole("button",{name:"Hardware",exact:true}).click();
  await openComponentSettings(page,"Change configuration");
  const control = page.getByLabel("Host CPU set",{exact:true});
  await control.fill("0-2");
  await openComponentSettings(page,"Change configuration");
  await expect(control).toBeHidden();
  await openComponentSettings(page,"Change configuration");
  await expect(control).toHaveValue("0-2");
});

for (const width of [390, 1280]) {
  test("VM records share the contextual navigation at " + width + "px", async ({page}) => {
    await page.route("**/api.php*", async route => {
      const key = new URL(route.request().url()).searchParams.get("resource");
      if (key !== "tasks") return route.fallback();
      return route.fulfill({json:[{id:"a".repeat(32), state:"succeeded", stage:"verified",
        plan:{change:{kind:"backup.verify", vmId:uuid, target:"b".repeat(32)}}}]});
    });
    await page.setViewportSize({width, height:844});
    await openInventory(page);
    await page.getByRole("button",{name:"Home services",exact:true}).click();
    const rail = page.locator(".avm-vm-context");
    const sections = rail.getByRole("navigation",{name:"VM sections",exact:true});
    for (const [name, list] of [
      ["Snapshots","Snapshot timeline"], ["VM backups","Backup sets"],
      ["Automation","Automation items"], ["Activity","VM tasks"],
    ]) {
      if (width < 600) await sections.getByRole("combobox").selectOption({label:name});
      else await sections.getByRole("button",{name,exact:true}).click();
      const items = rail.getByRole("navigation",{name:list,exact:true});
      await expect(items).toBeVisible();
      await expect(page.getByRole("navigation",{name:list,exact:true})).toHaveCount(1);
      const picker = items.locator("select");
      if (width < 600) {
        await expect(picker).toBeVisible();
        if (await picker.locator("option").count() > 1) await picker.selectOption({index:1});
      } else {
        await expect(items.locator("button[aria-current]")).toBeVisible();
      }
      await expect(page.locator(".avm-vm-body .avm-section-body")).toHaveAttribute("id", (await picker.getAttribute("aria-controls"))!);
      await expect(page.locator(".avm-vm-body .avm-section-menu")).toHaveCount(0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    }
  });
}

for (const width of [390, 1360]) for (const area of ["Backup center", "Tasks"]) {
  test(area + " preserves the central record and reading position at " + width + "px", async ({page}) => {
    await page.setViewportSize({width, height:760});
    // Account for the native WebGUI header and footer surrounding the plugin.
    await page.addStyleTag({content:"body {padding-block: 210px 180px}"});
    const backup = area === "Backup center", resource = backup ? "backups" : "tasks";
    const ids = Array.from({length:32}, (_,i) => (1000+i).toString(16).padStart(32,"0"));
    let fresh = false, blockRead: Promise<void> | undefined;
    await page.route("**/api.php*", async route => {
      if (new URL(route.request().url()).searchParams.get("resource") !== resource) return route.fallback();
      await blockRead;
      const rows = (fresh ? ["9".repeat(32), ...ids] : ids).map((id,i) => backup ? {
        id, vmId:uuid, vmName:"Reading room", created:new Date(1794900000000-i*60000).toISOString(),
        mode:"stopped-full", status:"completed", consistency:"shutdown", storedBytes:1024,
      } : {id, state:"succeeded", stage:"complete", message:"Journal " + id, plan:{change:{kind:"vm.start",vmId:uuid}}});
      return route.fulfill({json:backup ? {configured:true,directory:"/mnt/b/sets",sets:rows} : rows});
    });
    await page.getByRole("navigation",{name:"Advanced VM navigation"}).getByRole("button",{name:area, exact:true}).click();
    const rail=page.locator(".avm-host-record-rail");
    const detail=page.locator(".avm-host-record-detail");
    const picker=rail.getByRole("combobox");
    const key=(id:string)=> (backup ? "set:" : "") + id;
    const row=(id:string)=>rail.locator('[data-section-key="'+key(id)+'"]');
    async function pick(id:string) {
      if(width<600) await picker.selectOption(key(id));
      else await row(id).click();
      await expect(detail).toContainText(id);
    }
    const a=ids[11], b=ids[12];
    await pick(a);
    const box=await rail.boundingBox(), panel=await detail.boundingBox();
    if(width<600) {
      expect(box!.y+box!.height).toBeLessThanOrEqual(panel!.y+1);
      await expect(picker).toBeVisible();
    } else expect(box!.x+box!.width).toBeLessThan(panel!.x);
    if(backup) {
      const search=page.getByRole("searchbox",{name:"Search backup sets"});
      await openComponentSettings(page,"Backup integrity check");
      await search.fill("Reading room");
      await expect(detail.locator(".avm-setting-fold").filter({has:page.getByText("Backup integrity check",{exact:true}).and(page.locator("summary"))})).toHaveAttribute("open","");
      await expect(detail).toContainText(a);
    } else await detail.getByText("Journal details",{exact:true}).click();
    const position=()=>page.evaluate(()=>({y:scrollY, rail:document.querySelector(".avm-host-record-rail")!.scrollTop}));
    const place=async(y:number)=>{
      await page.evaluate(y=>window.scrollTo(0,y),y);
      await expect.poll(async()=>(await position()).y).toBe(y);
    };
    await place(135);
    const old = await position();
    fresh=true;
    if(backup) {
      let release!:()=>void;
      blockRead=new Promise<void>(resolve=>{release=resolve});
      // Keyboard activation keeps the user's viewport in place.
      await detail.getByRole("button",{name:"Refresh backup sets"}).evaluate(node=>node.click());
      await expect(detail.getByText("Reading backup manifests",{exact:true})).toBeVisible();
      await expect(detail).toContainText(a);
      expect(await position()).toEqual(old);
      release();blockRead=undefined;
    }
    await expect(row("9".repeat(32))).toHaveCount(1,{timeout:10000});
    await expect(detail).toContainText(a);
    expect((await position()).y).toEqual(old.y);
    if(backup) await expect(detail.locator(".avm-setting-fold").filter({has:page.getByText("Backup integrity check",{exact:true}).and(page.locator("summary"))})).toHaveAttribute("open","");
    else await expect(detail.locator(".avm-task-record")).toHaveAttribute("open","");
    if(width>600 && old.rail>0) expect((await position()).rail).toBeGreaterThan(old.rail);
    // Selecting adjacent visible rows keeps the viewport fixed. Record B also
    // gets its own reading position when the user uses browser Back directly.
    const prior=await position();
    await pick(b);
    const contents = detail.getByText("Backup contents and verification",{exact:true});
    if (backup) await contents.click();
    await place(175);
    const next=await position();
    let finishHistoryRead!:()=>void;
    blockRead=new Promise<void>(resolve=>{finishHistoryRead=resolve});
    await page.goBack();
    await expect(page.locator(".avm-host-records[data-restoring]")).toHaveCount(1);
    await expect.poll(async()=>(await position()).y).toEqual(prior.y);
    finishHistoryRead();blockRead=undefined;
    await expect(detail).toContainText(a);
    await expect.poll(position).toEqual(prior);
    await page.goForward();
    await expect(detail).toContainText(b);
    await expect.poll(position).toEqual(next);
    if (backup) {
      await expect(contents.locator("xpath=parent::details")).toHaveAttribute("open","");
      await page.reload();
      await expect(detail).toContainText(b);
      await expect(contents.locator("xpath=parent::details")).toHaveAttribute("open","");
    }
    expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  });
}

for (const width of [390, 1360]) {
  test("central scheduler keeps the saved plan and its scroll positions at " + width + "px", async ({page}, testInfo) => {
    await page.setViewportSize({width, height:844});
    const machines = Array.from({length:32}, (_,i) => ({
      uuid: i.toString(16).padStart(8,"0") + "-bbbb-cccc-dddd-eeeeeeeeeeee",
      name: "Worker " + String(i).padStart(2,"0"),
      state:"shut off", saved:definition, capabilities:{},
    }));
    const plans = machines.map((vm,i) => {
      const group = Math.floor(i/2);
      return {vmId:vm.uuid, group:"Batch " + group, groupId:"shared:" + group.toString(16).padStart(32,"0"),
        enabled:false, time:"03:00", timezone:"UTC", weekdays:[1,2,3]};
    });
    let settings = {revision:"s1", enabled:true, allowChanges:true, monitoring:false, organization:{},
      stateDirectory:"/mnt/test/state", backupDirectory:"/mnt/test/backup", backupSchedules:plans};
    let writes = 0;
    let pendingSettings: Promise<void> | undefined;
    await page.route("**/api.php*", async route => {
      const req = route.request();
      if (req.method() === "POST") {
        const body = JSON.parse(new URLSearchParams(req.postData()!).get("payload")!);
        expect(body.action).toBe("settings.apply");
        expect(body.revision).toBe(settings.revision);
        settings = {...body.settings, revision:"s" + (++writes+1)};
        return route.fulfill({json:{changed:true}});
      }
      switch (new URL(req.url()).searchParams.get("resource")) {
        case "vms": return route.fulfill({json:machines});
        case "settings":
          await pendingSettings;
          return route.fulfill({json:settings});
        default: return route.fallback();
      }
    });
    await page.reload();
    await page.addStyleTag({content:"body {padding-block: 210px 180px}"});
    await page.getByRole("navigation",{name:"Advanced VM navigation"}).getByRole("button",{name:"Backup center"}).click();
    await page.getByRole("button",{name:"Backup scheduler", exact:true}).click();
    const rail = page.locator(".avm-host-record-rail");
    const detail = page.locator(".avm-host-record-detail");
    const picker = rail.locator("select.avm-device-picker");
    const a = plans[18], b = plans[20];
    const selectPlan = async (id:string) => {
      if (width < 600) await picker.selectOption(id);
      else await rail.locator('[data-section-key="' + id + '"]').click();
    };
    const readPosition = () => page.evaluate(() => ({
      y:scrollY, rail:document.querySelector(".avm-host-record-rail")!.scrollTop,
      members:document.querySelector(".avm-schedule-members")!.scrollTop,
    }));
    async function place(y:number, railTop:number, members:number) {
      await page.evaluate(([y,r,m]) => {
        window.scrollTo(0,y);
        document.querySelector(".avm-host-record-rail")!.scrollTop = r;
        document.querySelector(".avm-schedule-members")!.scrollTop = m;
      }, [y,railTop,members]);
      const position = {y, rail:width < 600 ? 0 : railTop, members};
      await expect.poll(readPosition).toEqual(position);
      return position;
    }
    await selectPlan(a.groupId);
    await expect(detail.getByRole("heading",{name:a.group,exact:true})).toBeVisible();
    await expect(detail.getByRole("checkbox",{name:machines[18].name})).toBeChecked();
    await expect(detail.getByRole("checkbox",{name:machines[19].name})).toBeChecked();
    const railBox = (await rail.boundingBox())!, detailBox = (await detail.boundingBox())!;
    if (width < 600) {
      await expect(picker).toBeVisible();
      expect(railBox.y + railBox.height).toBeLessThanOrEqual(detailBox.y+1);
    } else expect(railBox.x + railBox.width).toBeLessThan(detailBox.x);
    const urlA = page.url();
    await detail.getByLabel("Schedule name").fill("Revised batch");
    await detail.getByLabel("Backup time",{exact:true}).fill("05:45");
    const submit = detail.getByRole("button",{name:"Save shared schedule"});
    await submit.evaluate(node=>node.focus({preventScroll:true}));
    const saved = await place(165, 180, 102);
    await page.keyboard.press("Enter");
    await expect(detail.getByRole("heading",{name:"Revised batch",exact:true})).toBeVisible();
    expect(writes).toBe(1);
    expect(settings.backupSchedules.filter(s=>s.groupId===a.groupId).map(s=>[s.vmId,s.time]))
      .toEqual([[machines[18].uuid,"05:45"],[machines[19].uuid,"05:45"]]);
    await expect(page).toHaveURL(urlA);
    await expect.poll(readPosition).toEqual(saved);
    await expect(submit).toBeFocused();
    await expect(rail.locator("button[aria-current]")).toHaveAttribute("data-section-key",a.groupId);
    await expect(picker).toHaveValue(a.groupId);
    // Capture the actual reading position immediately before switching records.
    const outgoing = rail.locator('[data-section-key="' + b.groupId + '"]');
    if (width >= 600) await outgoing.scrollIntoViewIfNeeded();
    else await picker.scrollIntoViewIfNeeded();
    const from = await readPosition();
    await selectPlan(b.groupId);
    await expect(detail.getByLabel("Schedule name")).toHaveValue(b.group);
    await expect(detail.getByRole("checkbox",{name:machines[20].name})).toBeChecked();
    const forward = await place(220, 245, 165);
    await page.goBack();
    await expect(detail.getByLabel("Schedule name")).toHaveValue("Revised batch");
    await expect(picker).toHaveValue(a.groupId);
    await expect.poll(readPosition).toEqual(from);
    await page.goForward();
    await expect(detail.getByLabel("Schedule name")).toHaveValue(b.group);
    await expect(picker).toHaveValue(b.groupId);
    await expect.poll(readPosition).toEqual(forward);
    expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
    // The host reads a different editor asynchronously. A history traversal can
    // scroll the outgoing document before the new settings have arrived.
    if (width < 600) await picker.selectOption("snapshots");
    else await rail.locator('[data-section-key="snapshots"]').click();
    await expect(detail.getByLabel("Enable this snapshot schedule")).toBeVisible();
    await selectPlan(b.groupId);
    const deep = await place(width < 600 ? 1000 : 495, 120, 150);
    let release!:()=>void;
    pendingSettings = new Promise(resolve=>{release=resolve});
    const readStarted = page.waitForRequest(req=>new URL(req.url()).searchParams.get("resource") === "settings");
    await page.goBack();
    await readStarted;
    // Simulate the embedding WebGUI moving its viewport during this request.
    await page.evaluate(() => window.scrollTo(0,100));
    await page.evaluate(() => new Promise<void>(resolve => requestAnimationFrame(()=>requestAnimationFrame(()=>resolve()))));
    release();
    pendingSettings = undefined;
    await expect(detail.getByLabel("Enable this snapshot schedule")).toBeVisible();
    await page.goForward();
    await expect(detail.getByLabel("Schedule name")).toHaveValue(b.group);
    await expect.poll(readPosition).toEqual(deep);
    // The VM backup view fetches its inventory independently. Each member has a
    // different history entry even though the shared schedule ID is identical.
    for (const [index, machine] of machines.slice(20,22).entries()) {
      const member = detail.locator(".avm-schedule-member").filter({has:page.getByRole("checkbox",{name:machine.name,exact:true})});
      const open = member.getByRole("button",{name:"Open VM schedule"});
      await open.focus();
      const central = await readPosition();
      await open.press("Enter");
      const vmLink = page.getByRole("button",{name:"Open shared schedule",exact:true});
      await expect(vmLink).toBeVisible();
      const vmHash = "#avm/vm/" + machine.uuid + "/backups/schedule:" + b.groupId;
      expect(decodeURIComponent(new URL(page.url()).hash)).toBe(vmHash);
      const vmY = 310 + index*70;
      await page.evaluate(y=>window.scrollTo(0,y),vmY);
      await expect.poll(()=>page.evaluate(()=>scrollY)).toBe(vmY);
      await page.goBack();
      await expect(detail.getByLabel("Schedule name")).toHaveValue(b.group);
      await expect.poll(readPosition).toEqual(central);
      await page.goForward();
      await expect(vmLink).toBeVisible();
      expect(decodeURIComponent(new URL(page.url()).hash)).toBe(vmHash);
      await expect.poll(()=>page.evaluate(()=>scrollY)).toBe(vmY);
      await page.goBack();
      await expect(detail.getByLabel("Schedule name")).toHaveValue(b.group);
      await expect.poll(readPosition).toEqual(central);
    }
    await rail.scrollIntoViewIfNeeded();
    await page.screenshot({path:testInfo.outputPath("scheduler.png")});
    // The forward entry still points to the original group after a member is removed.
    const removed = machines[21], retained = machines[20];
    await detail.getByRole("checkbox",{name:removed.name,exact:true}).uncheck();
    await submit.click();
    await expect(detail.getByRole("button",{name:"Open VM schedule"})).toHaveCount(1);
    await page.goForward();
    await expect(page.getByRole("heading",{name:removed.name,exact:true})).toBeVisible();
    await expect(page.getByRole("heading",{name:"VM not in this schedule"})).toBeVisible();
    await expect(page.getByText("Shared backup schedule · " + b.group,{exact:true})).toBeVisible();
    await expect(page.getByRole("button",{name:"Open shared schedule"})).toHaveCount(0);
    await page.goBack();
    await expect(detail.getByLabel("Schedule name")).toHaveValue(b.group);
    await detail.locator(".avm-schedule-member").filter({has:page.getByRole("checkbox",{name:retained.name,exact:true})})
      .getByRole("button",{name:"Open VM schedule"}).click();
    await expect(page.getByRole("button",{name:"Open shared schedule"})).toBeVisible();
    await expect(page.getByText("Selected VMs · " + retained.name,{exact:true})).toBeVisible();
    // A replacement group with the same name is a different schedule.
    settings.backupSchedules = settings.backupSchedules.map(s=>s.groupId===b.groupId ? {...s,groupId:"shared:"+"f".repeat(32)} : s);
    await page.reload();
    await expect(page.getByRole("heading",{name:"Selected schedule unavailable"})).toBeVisible();
    await expect(page.getByRole("heading",{name:"VM not in this schedule"})).toHaveCount(0);

  });
}

test("maintenance previews transitive dependencies, blockers and stale selections without writes", async ({page}) => {
  const ids = [1,2,3,4,5].map(n => "00000000-0000-4000-a000-00000000000" + n);
  const [db, api, web, idle, offline] = ids;
  const names = ["Database","API","Web","Independent","Cold"];
  const guests = ids.map((uuid,i) => ({uuid, name:names[i], state:i === 4 ? "shut off":"running", nativeAutostart:false,
    saved: {...definition, hotplug:{agent:true}, vcpus:i === 0 ? 6 : 4}, active:i === 4 ? undefined : definition, capabilities:{}}));
  const rules = Object.fromEntries(ids.slice(0,3).map((id,i) => [id, {after:i?[ids[i-1]]:[],ready:i===0?"agent":"running",timeout:30}]));
  let unavailable = false, lock = true, posts = 0;
  await page.route("**/api.php*", async route => {
    if (route.request().method() !== "GET") {posts++; return route.abort();}
    const key = new URL(route.request().url()).searchParams.get("resource");
    if (key === "vms") return route.fulfill({json:guests});
    if (key === "maintenance") {
      if (unavailable) return route.fulfill({status:503,json:{error:"Pool unavailable"}});
      return route.fulfill({json:{rules,order:[db,api,web],locks:lock?{[db]:{job:"held-backup",state:"recovery_required"}}:{},memory:{},blocked:""}});
    }
    return route.fallback();
  });
  await page.setViewportSize({width:390,height:844});
  await page.getByRole("button",{name:"Maintenance",exact:true}).click();
  const box=(name:string) => page.getByRole("checkbox",{name:new RegExp("^"+name+" ")});
  const panel=(title:string) => page.locator(".avm-card").filter({has:page.getByRole("heading",{name:title,exact:true})});
  await box("Database").check();
  await expect(panel("Maintenance blocked")).toContainText("held-backup");
  await expect(panel("Maintenance blocked")).toContainText("Web");
  for(const name of names.slice(1)) await box(name).check();
  await expect(panel("Shutdown order").locator("li")).toHaveText(["Web","API","Database"]);
  await expect(panel("Startup order").locator("li")).toHaveText(["Database","API","Web"]);
  await expect(panel("Impact by VM")).toContainText("Stays running");
  await expect(panel("Impact by VM")).toContainText("Already stopped. Stays off.");
  const refresh=page.getByRole("button",{name:"Refresh",exact:true});
  lock=false;
  await refresh.click();
  await expect(panel("No known blockers")).toBeVisible();
  unavailable=true;
  await refresh.click();
  await expect(page.getByText(/Maintenance preview unavailable/)).toBeVisible();
  await expect(panel("No known blockers")).toHaveCount(0);
  unavailable=false;
  guests.shift();
  await refresh.click();
  await expect(panel("Maintenance blocked")).toContainText(db);
  await page.getByRole("button",{name:"Remove missing VMs from selection"}).click();
  await expect(box(db)).toHaveCount(0);
  await expect(box("Cold")).toBeChecked();
  await expect(box("API")).toBeChecked();
  expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  expect(posts).toBe(0);
});

test("maintenance confirmation rejects changed readiness and is discarded on deselection", async ({page}) => {
  const id = "00000000-0000-4000-a000-000000000001";
  const vm = {uuid:id,name:"Database",state:"running",nativeAutostart:false,revision:"reviewed-domain",
    saved:{...definition,vcpus:6},active:definition,capabilities:{}};
  const rule = {after:[],ready:"running",timeout:30};
  let timeout = 1;
  const submissions: string[] = [];
  await page.route("**/api.php*", async route => {
    const request=route.request();
    if(request.method()==="POST"){
      const {action,change}=JSON.parse(new URLSearchParams(request.postData() || "").get("payload")!);
      submissions.push(action);
      expect(action).toBe("plan");
      expect(change.value).toBe(id);
      expect(change.target).toBe(vm.revision);
      return route.fulfill({json:{id:"maintenance-review",expires:new Date(Date.now()+60000).toISOString(),
        change,before:{order:id,["name-"+id]:vm.name,checks:JSON.stringify({[id]:{...rule,timeout}})}}});
    }
    const key=new URL(request.url()).searchParams.get("resource");
    if (key==="vms") return route.fulfill({json:[vm]});
    if (key==="maintenance") return route.fulfill({json:{rules:{[id]:rule},order:[id],locks:{},memory:{},blocked:""}});
    return route.fallback();
  });
  await page.getByRole("button",{name:"Maintenance",exact:true}).click();
  const box=page.getByRole("checkbox",{name:"Database running"});
  const review=page.getByRole("button",{name:"Review downtime"});
  const confirm=page.getByRole("button",{name:"Confirm and run maintenance"});
  await box.check();
  await expect(confirm).toHaveCount(0);
  await review.click();
  await expect(page.getByText("Maintenance order changed. Refresh and review again.")).toBeVisible();
  await expect(confirm).toHaveCount(0);
  timeout=rule.timeout;
  await review.click();
  await expect(confirm).toBeVisible();
  await box.uncheck();
  await expect(confirm).toHaveCount(0);
  expect(submissions).toEqual(["plan","plan"]);
});
