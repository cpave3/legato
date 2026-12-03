import { mkdirSync } from "node:fs"
import { join } from "node:path"
import { expect, test, type Page } from "@playwright/test"
import { scratchState, screenshotDir, webOrigin } from "./scratch"

// The Designs page (LEG-792) on a phone: reached from More, it lists the
// scratch Legato's designs, which wait for a verdict, and opens one.

async function signIn(page: Page) {
  const { token } = scratchState()
  await page.addInitScript(value => localStorage.setItem("legato:token:local", value), token)
}

test("a phone reaches Designs from More, lists every design and opens one", async ({ page }) => {
  const { designs } = scratchState()
  await signIn(page)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(`${webOrigin}/board`)
  // On a phone the Attention sheet opens by itself while designs wait; a
  // tap on More goes through it, as on every page (LEG-789).
  const attention = page.getByRole("dialog", { name: "Attention" })
  await expect(attention).toBeVisible()
  const more = await page.getByRole("navigation", { name: "Primary navigation" }).getByRole("button", { name: /^More/ }).boundingBox()
  if (!more) throw new Error("no More tab")
  await page.mouse.click(more.x + more.width / 2, more.y + more.height / 2)
  await expect(attention).toBeHidden()
  const count = Object.keys(designs).length
  await page.getByRole("dialog", { name: "More" }).getByRole("link", { name: `Designs: ${count} to decide` }).click()
  await expect(page).toHaveURL(/\/designs$/)
  await expect(page.getByRole("heading", { name: "Designs", level: 1 })).toBeVisible()

  const waiting = page.getByRole("region", { name: "Waiting for you" })
  await expect(waiting.getByRole("heading", { level: 3 })).toHaveCount(count)
  // Nothing on the page is wider than the phone.
  expect(await page.evaluate<number>("document.documentElement.scrollWidth")).toBeLessThanOrEqual(390)
  mkdirSync(screenshotDir, { recursive: true })
  await page.screenshot({ path: join(screenshotDir, "designs-page-phone.png"), fullPage: true })

  const first = Object.values(designs)[0]
  await waiting.locator(`a[href="/designs/${first}"]`).click()
  await expect(page).toHaveURL(new RegExp(`/designs/${first}$`))
})
