import { readFileSync } from "node:fs"
import { expect, it } from "vitest"
import { SCOPE_COMMAND } from "./scope-runtime"

const manifest = JSON.parse(readFileSync(new URL("../manifest.json", import.meta.url), "utf8")) as {
  permissions: string[]
  commands: Record<string, { suggested_key?: { default?: string } }>
  side_panel: { default_path: string }
}

// tabs.captureVisibleTab needs activeTab or <all_urls>; an origin's access
// is not enough. activeTab is given when Scope's shortcut is used on the
// page, which is how pin mode starts.
it("may take a screenshot of the tab Scope's shortcut was used on", () => {
  expect(manifest.permissions).toContain("activeTab")
  expect(manifest.permissions).not.toContain("<all_urls>")
})

// The toolbar button opens the sidebar (setPanelBehavior), so Scope has a
// command of its own: _execute_action would now open the sidebar.
it("gives Scope a shortcut and a context-menu item, apart from the button", () => {
  expect(manifest.permissions).toContain("contextMenus")
  expect(manifest.commands[SCOPE_COMMAND]?.suggested_key?.default).toBe("Alt+Shift+P")
  expect(manifest.commands._execute_action).toBeUndefined()
  expect(manifest.side_panel.default_path).toBe("sidepanel.html")
})
