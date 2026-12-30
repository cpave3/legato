import { expect, test, type Page } from "@playwright/test"
import { settingsSections } from "../src/lib/settingsCatalog"
import { scratchState, webOrigin } from "./scratch"

// The scratch server has designs waiting. Only an explicit request should
// open Attention, and the tabs must stay reachable while it is open.

const phones = [
  { name: "iPhone", width: 390, height: 844 },
  { name: "Android", width: 412, height: 915 },
]

const tabs = [
  { name: /^Mission/, path: "/mission" },
  { name: /^Board/, path: "/board" },
  { name: /^Agents/, path: "/agents" },
  { name: /^Review/, path: "/review" },
]

async function signIn(page: Page) {
  const { token } = scratchState()
  await page.addInitScript(value => localStorage.setItem("legato:token:local", value), token)
}

const tabBar = (page: Page) => page.getByRole("navigation", { name: "Primary navigation" })
const attention = (page: Page) => page.getByRole("dialog", { name: "Attention" })

// tap taps a tab as a finger would: at its middle, through whatever is on top.
async function tap(page: Page, name: RegExp) {
  const box = await tabBar(page).getByRole(name.source.includes("More") ? "button" : "link", { name }).boundingBox()
  if (!box) throw new Error(`no tab ${name}`)
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2)
}

async function openWithSheet(page: Page, path: string) {
  await page.goto(`${webOrigin}${path}`)
  await expect(page.getByRole("heading", { name: "Settings", level: 1 })).toBeVisible()
  await expect(tabBar(page).getByRole("button", { name: /^More, Attention: [1-9]/ })).toBeVisible()
  await expect(attention(page)).toBeHidden()
  await tap(page, /^More/)
  await page.getByRole("button", { name: /^Attention: / }).click()
  await expect(attention(page)).toBeVisible()
}

for (const phone of phones) {
  test.describe(`${phone.name} ${phone.width}×${phone.height}`, () => {
    test.beforeEach(async ({ page }) => {
      await signIn(page)
      await page.setViewportSize({ width: phone.width, height: phone.height })
    })

    test("More opens Attention in place and regains focus after dismissal", async ({ page }) => {
      const path = "/settings#connections"
      await openWithSheet(page, path)
      const more = tabBar(page).getByRole("button", { name: /^More/ })
      const menu = page.getByRole("dialog", { name: "More" })
      await expect(menu).toHaveCount(0)
      await expect(attention(page).locator(":focus")).toHaveCount(1)
      await expect(page).toHaveURL(webOrigin + path)
      await page.keyboard.press("Escape")
      await expect(more).toBeFocused()

      await page.keyboard.press("Enter")
      await page.keyboard.press("Tab")
      await expect(menu.getByRole("button", { name: /^Attention: / })).toBeFocused()
      await page.keyboard.press("Enter")
      await expect(menu).toHaveCount(0)
      await attention(page).getByRole("button", { name: "Close" }).click()
      await expect(more).toBeFocused()
      await expect(page).toHaveURL(webOrigin + path)
    })

    test("every tab takes a tap from Settings while the Attention sheet is open", async ({ page }) => {
      for (const tab of tabs) {
        await openWithSheet(page, "/settings")
        await tap(page, tab.name)
        await expect(page).toHaveURL(new RegExp(`${tab.path}(\\?|#|$)`))
        await expect(attention(page)).toBeHidden()
      }
      await openWithSheet(page, "/settings")
      await tap(page, /^More/)
      await expect(page.getByRole("dialog", { name: "More" })).toBeVisible()
      await expect(attention(page)).toBeHidden()
    })

    test("a tab takes a tap from each Settings section", async ({ page }) => {
      for (const [index, section] of settingsSections.entries()) {
        const tab = tabs[index % tabs.length]
        await openWithSheet(page, `/settings#${section.id}`)
        await tap(page, tab.name)
        await expect(page, section.id).toHaveURL(new RegExp(`${tab.path}(\\?|#|$)`))
      }
    })

    test("Settings' own controls and dialog still work around the sheet", async ({ page }) => {
      await openWithSheet(page, "/settings#connections")
      // A tap on the dimmed page closes the sheet.
      await page.mouse.click(phone.width / 2, 40)
      await expect(attention(page)).toBeHidden()

      await page.getByRole("button", { name: "Pair a device" }).click()
      const pair = page.getByRole("dialog").filter({ hasText: /pair/i })
      await expect(pair).toBeVisible()
      await page.keyboard.press("Escape")
      await expect(pair).toBeHidden()

      await page.getByRole("link", { name: "Back to Settings" }).click()
      await page.getByRole("link", { name: /^Appearance/ }).click()
      await expect(page).toHaveURL(/#appearance$/)
      await tap(page, /^Board/)
      await expect(page).toHaveURL(/\/board$/)
    })

    test("More opens on top of a workflow node's sheet", async ({ page }) => {
      await page.goto(`${webOrigin}/workflows/review-loop`)
      await expect(attention(page)).toBeHidden()
      await page.getByRole("button", { name: /^Step: / }).first().click()
      const node = page.getByRole("dialog").filter({ has: page.getByRole("button", { name: "Close" }) })
      await expect(node).toHaveCount(1)

      await tap(page, /^More/)
      const more = page.getByRole("dialog", { name: "More" })
      await expect(more).toBeVisible()
      // Both sheets reach down to the tab bar, and More must paint on top
      // there. The node's sheet is inert under More, and a hit test passes
      // through inert elements, so look with inert lifted for a moment.
      const box = (await more.boundingBox())!
      await page.locator("[inert]").evaluateAll(elements => elements.forEach(element => { element.removeAttribute("inert"); element.setAttribute("data-was-inert", "") }))
      const onTop = await page.locator("body").evaluate((body, [x, y]) =>
        body.ownerDocument.elementFromPoint(x, y)?.closest('[role="dialog"]')?.getAttribute("aria-label"), [box.x + box.width / 2, box.y + box.height - 12])
      await page.locator("[data-was-inert]").evaluateAll(elements => elements.forEach(element => { element.setAttribute("inert", ""); element.removeAttribute("data-was-inert") }))
      expect(onTop).toBe("More")
    })

    test("the More sheet gives way to the tab bar", async ({ page }) => {
      await openWithSheet(page, "/settings")
      await tap(page, /^More/)
      const more = page.getByRole("dialog", { name: "More" })
      await expect(more).toBeVisible()
      // More again closes it, and a tap on the dimmed page does too.
      await tap(page, /^More/)
      await expect(more).toBeHidden()
      await tap(page, /^More/)
      await expect(more).toBeVisible()
      await page.mouse.click(phone.width / 2, 20)
      await expect(more).toBeHidden()
      // A tab leaves it for its page.
      await tap(page, /^More/)
      await expect(more).toBeVisible()
      await tap(page, /^Agents/)
      await expect(page).toHaveURL(/\/agents/)
      await expect(more).toBeHidden()
    })
  })
}
