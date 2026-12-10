import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { expect, test, type Page } from "@playwright/test"
import { repoRoot, scratchRun, scratchState, screenshotDir, webOrigin, WEB_PORT } from "./scratch"

// A plan that embeds a design (LEG-1051): submitted with the CLI on the
// scratch Legato, as an agent does, after the sidebar design the global
// setup submitted. The plan page draws the named frames live from the
// design content origin, in the canvas's sandbox.

const contentOrigin = `http://localhost:${WEB_PORT + 1}`

async function signIn(page: Page) {
  const { token } = scratchState()
  await page.addInitScript(value => localStorage.setItem("legato:token:local", value), token)
}

function submitPlan(markdown: string): string {
  const dir = mkdtempSync(join(tmpdir(), "lg-plan-"))
  try {
    writeFileSync(join(dir, "plan.md"), markdown)
    const out = scratchRun("plan", "submit", dir, "--task", scratchState().taskId, "--name", "sidebar-plan", "--json")
    return (JSON.parse(out.slice(out.indexOf("{"))) as { plan: { id: string } }).plan.id
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
}

const plan = [
  "# Collapsible sidebar",
  "",
  "## Solution",
  "",
  "Replace the top bar with a sidebar that collapses on the desktop and slides in on a phone.",
  "",
  "```design",
  "name: sidebar",
  "frames: [desktop, phone]",
  "```",
  "",
  "The sidebar keeps the counts each page shows today.",
  "",
].join("\n")

test("a plan draws the design it embeds from the content origin, and says when it is newer", async ({ page }) => {
  const { designs } = scratchState()
  const planId = submitPlan(plan)
  await signIn(page)
  await page.setViewportSize({ width: 1500, height: 1000 })
  await page.goto(`${webOrigin}/plans/${encodeURIComponent(planId)}`)

  const embed = page.getByRole("region", { name: "Design Sidebar navigation" })
  await expect(embed).toBeVisible()
  const frames = embed.locator("iframe")
  await expect(frames).toHaveCount(2)
  for (const frame of await frames.all()) {
    expect(await frame.getAttribute("sandbox")).toBe("allow-scripts")
    expect(await frame.getAttribute("src")).toMatch(new RegExp(`^${contentOrigin}/r/dr-`))
  }
  // The frame's own page loaded, in its opaque origin.
  await expect(page.frameLocator('iframe[title="Design frame: Desktop"]').getByRole("heading", { name: "Board" })).toBeVisible()
  await expect(embed.getByRole("link", { name: "Open in Designs" })).toHaveAttribute("href", `/designs/${designs.sidebar}?revision=1`)
  mkdirSync(screenshotDir, { recursive: true })
  await page.screenshot({ path: join(screenshotDir, "plan-design-embed-wide.png"), fullPage: true })

  await embed.getByRole("button", { name: "Open frame Phone large" }).click()
  const large = page.getByRole("dialog", { name: "Phone, large" })
  await expect(large.locator("iframe")).toHaveAttribute("sandbox", "allow-scripts")
  await page.screenshot({ path: join(screenshotDir, "plan-design-embed-large.png") })
  await page.keyboard.press("Escape")
  await expect(large).toBeHidden()

  // The design's second revision: the plan keeps revision 1 and says so.
  scratchRun("design", "submit", join(repoRoot, "testdata", "designs", "sidebar"), "--task", scratchState().taskId, "--json")
  await page.reload()
  await expect(embed.getByText("This design has a newer revision, 2.")).toBeVisible()
  await expect(embed.getByRole("link", { name: "See revision 2" })).toHaveAttribute("href", `/designs/${designs.sidebar}`)
  await expect(embed.getByRole("link", { name: "Open in Designs" })).toHaveAttribute("href", `/designs/${designs.sidebar}?revision=1`)

  await page.screenshot({ path: join(screenshotDir, "plan-design-embed-newer.png"), fullPage: true })

  await page.setViewportSize({ width: 390, height: 844 })
  // On a phone the Attention sheet opens by itself while designs wait.
  const attention = page.getByRole("dialog", { name: "Attention" })
  if (await attention.isVisible()) await page.keyboard.press("Escape")
  await expect(attention).toBeHidden()
  await embed.scrollIntoViewIfNeeded()
  await expect(embed).toBeVisible()
  expect(await page.evaluate<number>("document.documentElement.scrollWidth")).toBeLessThanOrEqual(390)
  await embed.screenshot({ path: join(screenshotDir, "plan-design-embed-phone.png") })
})
