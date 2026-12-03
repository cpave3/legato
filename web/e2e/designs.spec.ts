import { mkdirSync } from "node:fs"
import { join } from "node:path"
import { expect, test, type Page, type Request } from "@playwright/test"
import { scratchState, screenshotDir, WEB_PORT, webOrigin } from "./scratch"

// Designs in a real browser (LEG-768), against the scratch Legato of
// global-setup.ts: journey 4 (a design's code cannot reach Legato) and
// journeys 2 and 3 (the operator pins a comment on a frame).

const contentPort = WEB_PORT + 1

async function signIn(page: Page) {
  const { token } = scratchState()
  await page.addInitScript(value => localStorage.setItem("legato:token:local", value), token)
}

function frameRequests(page: Page): Request[] {
  const seen: Request[] = []
  page.on("request", request => {
    let frame
    try {
      frame = request.frame()
    } catch {
      // A service worker's request has no frame.
      return
    }
    if (frame !== page.mainFrame()) seen.push(request)
  })
  return seen
}

test("a hostile design cannot reach Legato's API, page, cookies or storage", async ({ page }) => {
  const { designs } = scratchState()
  await signIn(page)
  const fromFrames = frameRequests(page)
  const entry = page.waitForResponse(response => response.url().startsWith(`http://localhost:${contentPort}/r/`) && response.url().endsWith("/index.html"))

  await page.goto(`${webOrigin}/designs/${designs.hostile}`)
  const iframe = page.locator('iframe[title="Design frame: Probe"]')
  await expect(iframe).toBeVisible()
  expect(await iframe.getAttribute("sandbox")).toBe("allow-scripts")
  expect(await iframe.getAttribute("src")).toMatch(new RegExp(`^http://localhost:${contentPort}/r/dr-[0-9a-f]{32}/index\\.html$`))
  expect(await page.locator("iframe[sandbox*='allow-same-origin']").count()).toBe(0)

  const csp = (await entry).headers()["content-security-policy"] ?? ""
  expect(csp).toContain("connect-src 'none'")
  expect(csp).toContain("sandbox allow-scripts")
  expect(csp).toContain(`frame-ancestors ${webOrigin}`)

  const frame = page.frameLocator('iframe[title="Design frame: Probe"]')
  await expect(frame.locator("body")).toHaveAttribute("data-done", "true")
  const checks = frame.locator("li[data-check]")
  const outcomes = await checks.evaluateAll(items => items.map(item => ({ check: item.getAttribute("data-check"), outcome: item.getAttribute("data-outcome"), text: item.textContent })))
  expect(outcomes.map(item => item.check).sort()).toEqual([
    "document-cookie", "fetch-legato", "fetch-legato-ws-token", "fetch-relative", "image-beacon",
    "local-storage", "parent-document", "session-storage", "top-document", "window-open",
  ])
  for (const item of outcomes) expect(item, item.text ?? "").toMatchObject({ outcome: "blocked" })

  // Nothing the frame did reached Legato. Chromium reports a request the
  // frame's CSP refused (the image beacon) before refusing it, so each one
  // the frame aimed at Legato must have failed as blocked, with no answer.
  const toLegato = fromFrames.filter(request => request.url().includes("/api/") || request.url().startsWith(webOrigin))
  for (const request of toLegato) {
    expect(await request.response(), request.url()).toBeNull()
    expect(request.failure()?.errorText ?? "", request.url()).toMatch(/csp|blocked/i)
  }
  // And Legato's page is where it was.
  expect(page.url()).toBe(`${webOrigin}/designs/${designs.hostile}`)
})

test("the operator pins a comment on the phone frame and sees it in the list", async ({ page, request }) => {
  const { designs, token } = scratchState()
  await signIn(page)
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto(`${webOrigin}/designs/${designs.sidebar}`)
  await expect(page.frameLocator('iframe[title="Design frame: Desktop"]').locator(".sidebar")).toBeVisible()
  await expect(page.frameLocator('iframe[title="Design frame: Phone"]').locator("#menu")).toBeVisible()

  await page.getByRole("button", { name: "Pin", exact: true }).click()
  const overlay = page.getByLabel("Place a pin on Phone")
  const box = await overlay.boundingBox()
  if (!box) throw new Error("the phone frame has no box")
  // The menu button, near the top left of the phone frame.
  await overlay.click({ position: { x: box.width * 0.12, y: box.height * 0.04 } })
  await page.getByLabel("Pin comment").fill("Make the menu button bigger")
  await page.getByRole("button", { name: "Save pin" }).click()

  const comments = page.getByRole("region", { name: "Design comments" })
  await expect(comments.getByText("Make the menu button bigger")).toBeVisible()
  await expect(page.getByRole("region", { name: "Design canvas" }).getByRole("button", { name: /Pin 1: Make the menu button bigger/ })).toBeVisible()

  const saved = await request.get(`${webOrigin}/api/designs/${designs.sidebar}`, { headers: { Authorization: `Bearer ${token}` } })
  const view = await saved.json() as { comments: { frame_id?: string; x?: number; y?: number; viewport_w?: number; viewport_h?: number; hint_selector?: string; hint_text?: string; body: string }[] }
  const pin = view.comments.find(item => item.body === "Make the menu button bigger")
  expect(pin).toMatchObject({ frame_id: "phone", viewport_w: 390, viewport_h: 844 })
  expect(pin?.x).toBeCloseTo(0.12, 1)
  expect(pin?.y).toBeCloseTo(0.04, 1)
  // The frame's pin helper answered what is there.
  expect(pin?.hint_selector).toContain("menu")
  await expect(comments.getByText(/button#menu/)).toBeVisible()

  mkdirSync(screenshotDir, { recursive: true })
  await page.getByRole("button", { name: "Fit" }).click()
  await page.screenshot({ path: join(screenshotDir, "design-canvas-desktop-1440.png") })
})

test("on a phone the design shows one frame at a time", async ({ page }) => {
  const { designs } = scratchState()
  await signIn(page)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(`${webOrigin}/designs/${designs.sidebar}`)
  // A phone opens with the Attention sheet over the page while anything
  // needs the operator (the proposed designs do): close it first.
  const sheet = page.getByRole("dialog", { name: "Attention" })
  await sheet.getByRole("button", { name: "Close" }).click()
  await expect(sheet).toBeHidden()
  await expect(page.frameLocator('iframe[title="Design frame: Desktop"]').locator(".sidebar")).toBeVisible()
  expect(await page.locator("iframe").count()).toBe(1)
  await page.getByRole("tab", { name: "Phone" }).click()
  await expect(page.frameLocator('iframe[title="Design frame: Phone"]').locator("#menu")).toBeVisible()
  expect(await page.locator("iframe").count()).toBe(1)
  mkdirSync(screenshotDir, { recursive: true })
  await page.screenshot({ path: join(screenshotDir, "design-canvas-phone-390.png"), fullPage: true })
})
