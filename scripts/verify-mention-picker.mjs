// The native composer's @ mention picker (LEG-1138): typing @ offers
// worktree siblings in an ordinary conversation and every active agent
// in the Reeve's, and Enter chooses without sending. Real
// NativeAgentPanel and application CSS, fixture API only.
// Start web's Vite server on a dedicated loopback port, then pass its
// origin: node scripts/verify-mention-picker.mjs http://127.0.0.1:<port> [out-dir]
import assert from 'node:assert/strict'
import { mkdir } from 'node:fs/promises'
import { resolve } from 'node:path'
const { chromium } = await import(process.env.PLAYWRIGHT_MODULE || 'playwright')
const origin = process.argv[2]
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/, 'Use an isolated loopback fixture server')
const output = resolve(process.argv[3] ?? '/tmp/mention-picker')
await mkdir(output, { recursive: true })
const browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_PATH })
const failures = []
try {
  for (const [fixture, want] of [['', ['agent-2']], ['?reeve', ['agent-1', 'agent-2', 'agent-3', 'agent-4']]]) {
    for (const width of [1280, 390]) {
      const phone = width < 640
      const page = await browser.newPage({ viewport: { width, height: phone ? 800 : 900 }, isMobile: phone, hasTouch: phone, deviceScaleFactor: phone ? 2 : 1 })
      const errors = []
      page.on('pageerror', error => errors.push(String(error)))
      await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
      await page.goto(`${origin}/src/test/mention-preview.html${fixture}`)
      const box = page.getByRole('textbox', { name: 'Message', exact: true })
      await box.waitFor()
      await page.evaluate(() => document.fonts.ready)
      await box.click()
      await box.fill('@')
      const options = page.getByRole('option')
      await options.first().waitFor()
      assert.deepEqual(await options.allInnerTexts().then(texts => texts.map(text => text.split('\n')[0].replace('@', '').trim())), want, `${fixture} at ${width}px: offered agents`)
      const rect = await options.first().boundingBox()
      assert.ok(rect && rect.height >= 44, `${fixture} at ${width}px: first row is a touch target`)
      assert.equal(await page.getByRole('listbox').boundingBox().then(b => b && b.height <= 900), true)
      await page.screenshot({ path: `${output}/mention-${fixture ? 'reeve-' : ''}${width}.png` })
      await page.keyboard.press('Enter')
      assert.equal(await box.inputValue(), `@${want[0]}`, `${fixture} at ${width}px: Enter inserts the reference`)
      assert.equal(await box.evaluate(el => el === document.activeElement), true)
      assert.deepEqual(errors, [])
      await page.close()
    }
  }
} catch (error) {
  failures.push(String(error))
} finally {
  await browser.close()
}
if (failures.length) {
  console.error(failures.join('\n'))
  process.exit(1)
}
console.log('mention picker verified at 1280 and 390 px, ordinary and Reeve')
