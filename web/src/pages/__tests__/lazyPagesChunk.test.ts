import { readdirSync, readFileSync, statSync } from "node:fs"
import { join, relative } from "node:path"
import { describe, expect, it } from "vitest"

// lazyPages.ts gives most pages a chunk of their own, so the main bundle
// stays under the service worker's 2 MiB precache limit. A static import of
// one of those pages anywhere else would pull it back into the main bundle.
const src = join(__dirname, "..", "..")
const lazyPages = readFileSync(join(src, "pages", "lazyPages.ts"), "utf8")
const modules = [...lazyPages.matchAll(/import\("\.\/([\w-]+)"\)/g)].map(match => match[1])

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap(name => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return name === "__tests__" || name === "test" ? [] : sources(path)
    return /\.(ts|tsx)$/.test(name) && !/\.test\.tsx?$/.test(name) ? [path] : []
  })
}

describe("the lazy pages", () => {
  it("are listed", () => {
    expect(modules).toContain("WorkflowsPage")
    expect(modules).toContain("Settings")
  })

  it("are imported only through lazyPages", () => {
    const offenders = sources(src).flatMap(path => {
      const text = readFileSync(path, "utf8")
      return modules.filter(module => new RegExp(`^import\\s+(?!type\\b)[^"']*from\\s+["'](\\.{1,2}/)+(pages/)?${module}["']`, "m").test(text)).map(module => `${relative(src, path)} imports ${module}`)
    })
    expect(offenders).toEqual([])
  })
})
