// SPDX-License-Identifier: GPL-2.0-only
import { el, field } from "./dom";
import { t } from "./i18n";

type NativeTree = {
  (node: HTMLElement): {
    fileTreeAttach(
      options: object,
      file: (path: string) => void,
      folder: (path: string) => void,
    ): void;
    stop(clear: boolean, finish: boolean): unknown;
  };
  fn: { fileTreeAttach?: unknown };
};
const hostTree = () => (window as Window & { jQuery?: NativeTree }).jQuery;
let loading: Promise<void> | undefined;

function closeMenu(menu: HTMLElement) {
  hostTree()?.(menu).stop?.(true, true);
  menu.style.display = "none";
}

// The native attachment reuses an existing .fileTree beside the input. Keep
// one outside-click handler for the page as VM and settings fields are redrawn.
// Collapse after the browser resolves the clicked control. Hiding an inline
// tree on mousedown can move Apply out from under the pointer before mouseup.
document.addEventListener("click", (event) => {
  const target = event.target;
  if (!(target instanceof Element)) return;
  const current = target.closest(".avm-path-control");
  for (const menu of document.querySelectorAll<HTMLElement>(
    ".avm-path-control > .fileTree",
  ))
    if (menu.parentElement !== current && menu.style.display !== "none")
      closeMenu(menu);
});

function loadTree() {
  if (!loading) {
    loading = new Promise<void>((resolve, reject) => {
      const script = document.createElement("script");
      script.src = "/plugins/dynamix/javascript/jquery.filetree.js";
      script.onload = () => resolve();
      script.onerror = () => reject(new Error());
      document.head.append(script);
    }).finally(() => {
      loading = undefined;
    });
  }
  return loading;
}

export function browseField(
  name: string,
  input: HTMLInputElement,
  kind: "directory" | "disk" | "iso" | "share" = "directory",
  picked?: (path: string) => void,
) {
  const label = field(name, input);
  const control = el("div", "", "avm-path-control");
  const menu = el("div", "", "textarea fileTree");
  menu.style.display = "none";
  input.before(control);
  control.append(input, menu);
  let bound = false,
    opening = false;
  const filter =
    kind === "disk"
      ? "img,raw,qcow2"
      : kind === "iso"
        ? "iso"
        : "DIRECTORIES_ONLY";

  function select(path: string) {
    path = path.replace(/\/+$/, "");
    if (
      !/^\/mnt\/[^/]+\/.+/.test(path) ||
      (kind === "share"
        ? /^\/mnt\/(?:user0?|disk[^/]*|rootshare|addons)\//
        : /^\/mnt\/(?:user0?|disk[^/]*|remotes|rootshare|addons)\//
      ).test(path) ||
      path
        .split("/")
        .slice(1)
        .some((p) => !p || p === "." || p === "..")
    )
      return;
    input.value = path;
    picked?.(path);
    input.dispatchEvent(new Event("input", { bubbles: true }));
    input.dispatchEvent(new Event("change", { bubbles: true }));
    if (kind !== "directory" && kind !== "share") {
      closeMenu(menu);
      input.focus();
    }
  }

  function bind() {
    const jq = hostTree();
    if (!jq?.fn.fileTreeAttach) return false;
    if (!bound) {
      jq(input).fileTreeAttach(
        {
          pickroot: "/mnt/",
          picktop: "/mnt/",
          pickfilter: filter,
          pickmatch:
            kind === "share"
              ? String.raw`^(?!\/mnt\/(?:user0?|disk[^\/]*|rootshare|addons)(?:\/|$))`
              : String.raw`^(?!\/mnt\/(?:user0?|disk[^\/]*|remotes|rootshare|addons)(?:\/|$))`,
        },
        (file) => {
          if (kind !== "directory" && kind !== "share") select(file);
        },
        (folder) => {
          if (kind === "directory" || kind === "share") select(folder);
        },
      );
      bound = true;
    }
    return true;
  }

  if (!bind()) {
    input.addEventListener("click", async () => {
      if (bound || opening) return;
      opening = true;
      try {
        if (!hostTree()?.fn.fileTreeAttach) await loadTree();
        if (!bind()) throw new Error();
        if (input.isConnected && document.activeElement === input)
          input.click();
      } catch {
        input.title = t(
          "The Unraid file browser is unavailable. You can enter the path manually.",
        );
      } finally {
        opening = false;
      }
    });
  }
  control.addEventListener("keydown", (event) => {
    if (
      event.key === "ArrowDown" &&
      event.target === input &&
      menu.style.display === "none"
    ) {
      event.preventDefault();
      input.click();
    } else if (event.key === "Escape" && menu.style.display !== "none") {
      event.preventDefault();
      closeMenu(menu);
      input.focus();
    }
  });
  return label;
}
