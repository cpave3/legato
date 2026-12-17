import { readdirSync, readFileSync, statSync } from "node:fs"
import { join, relative } from "node:path"
import { describe, expect, it } from "vitest"

// The YAML editor is loaded only by the pages that edit a workflow, and the
// knowledge room's editor only by the room page: CodeMirror is imported by
// those editors alone, and each editor only through a dynamic import, so
// CodeMirror and the schema stay in their chunks.
const src = join(__dirname, "..", "..", "..")
const editorDirs = [join("components", "workflow-editor"), join("components", "knowledge", "RoomEditor.tsx"), join("components", "knowledge", "roomSync.ts"), join("components", "knowledge", "roomBlocks.tsx")]

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap(name => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return name === "__tests__" || name === "test" ? [] : sources(path)
    return /\.(ts|tsx)$/.test(name) && !/\.test\.tsx?$/.test(name) ? [path] : []
  })
}

describe("the workflow editor chunk", () => {
  it("is, with the room editor, the only code that imports CodeMirror", () => {
    const offenders = sources(src).filter(path => !editorDirs.some(dir => relative(src, path).startsWith(dir))).filter(path => /from\s+["']@codemirror\//.test(readFileSync(path, "utf8")))
    expect(offenders.map(path => relative(src, path))).toEqual([])
  })

  it("is reached only through a dynamic import", () => {
    const offenders = sources(src).filter(path => /^import\s+(?!type\b).*(workflow-editor\/(WorkflowYamlEditor|WorkflowBuilder|WorkflowOutline|WorkflowStart)|knowledge\/(RoomEditor|roomSync|roomBlocks))["']/m.test(readFileSync(path, "utf8")))
    expect(offenders.map(path => relative(src, path))).toEqual([])
  })

  it("keeps the schema out of the pages", () => {
    const offenders = sources(join(src, "pages")).filter(path => /^import\s+(?!type\b).*lib\/workflow(Schema|Expressions|Document)["']/m.test(readFileSync(path, "utf8")))
    expect(offenders.map(path => relative(src, path))).toEqual([])
  })
})
