// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest"
import type { TicketProvider } from "../ticket-providers"
import { parseTicketKey, providerForOrigin } from "./tickets"

const KEY_PATTERN = "^[A-Z][A-Z0-9_]*-[0-9]+$"
const jira: TicketProvider = { name: "jira", label: "Jira", web_origin: "https://example.atlassian.net", key_pattern: KEY_PATTERN }
const burnlite: TicketProvider = { name: "burnlite", label: "Burnlite", web_origin: "https://burnlite.test:8443", key_pattern: KEY_PATTERN }

describe("providerForOrigin", () => {
  it("finds the provider whose web origin is the page's origin", () => {
    expect(providerForOrigin([jira, burnlite], "https://burnlite.test:8443")).toBe(burnlite)
    expect(providerForOrigin([jira, burnlite], "https://example.atlassian.net")).toBe(jira)
    expect(providerForOrigin([jira, burnlite], "https://other.atlassian.net")).toBeUndefined()
  })

  it("skips providers the extension cannot read keys for", () => {
    const linear = { ...jira, name: "linear", web_origin: "https://linear.app" }
    expect(providerForOrigin([linear], "https://linear.app")).toBeUndefined()
  })
})

describe("parseTicketKey for Jira", () => {
  it("extracts an uppercase issue key from a browse URL on the provider's site", () => {
    expect(parseTicketKey(jira, "https://example.atlassian.net/browse/AG-9804", document)).toBe("AG-9804")
    expect(parseTicketKey(jira, "https://example.atlassian.net/browse/ag-9804", document)).toBe("AG-9804")
    expect(parseTicketKey(jira, "https://example.atlassian.net/browse/AG-9804/comments", document)).toBe("AG-9804")
  })

  it.each([
    "https://example.atlassian.net/issues/AG-9804",
    "https://other.atlassian.net/browse/AG-9804",
    "https://example.atlassian.net/browse/not-a-ticket",
    "not a url",
  ])("rejects %s", (url) => expect(parseTicketKey(jira, url, document)).toBeNull())

  it("rejects a key the provider's pattern does not accept", () => {
    expect(parseTicketKey({ ...jira, key_pattern: "^AG-[0-9]+$" }, "https://example.atlassian.net/browse/XY-1", document)).toBeNull()
  })
})

describe("parseTicketKey for Burnlite", () => {
  beforeEach(() => { document.body.innerHTML = "<main></main>" })

  it("reads the key from a key link", () => {
    expect(parseTicketKey(burnlite, "https://burnlite.test:8443/EST-42", document)).toBe("EST-42")
  })

  it("reads the key a project page keeps in ?item=", () => {
    expect(parseTicketKey(burnlite, "https://burnlite.test:8443/project/0b7c6c1e-2f4a-4c55-9c1e-5d3e0f2a1b9c?item=EST-7", document)).toBe("EST-7")
  })

  it("reads the key from the open task drawer when the address has none", () => {
    document.body.innerHTML = `<div data-testid="task-drawer"><span data-testid="item-key"> EST-9 </span></div>`
    expect(parseTicketKey(burnlite, "https://burnlite.test:8443/project/0b7c6c1e", document)).toBe("EST-9")
  })

  it("ignores an item key outside the task drawer", () => {
    document.body.innerHTML = `<ul><li data-testid="item-key">EST-9</li></ul>`
    expect(parseTicketKey(burnlite, "https://burnlite.test:8443/project/0b7c6c1e", document)).toBeNull()
  })

  it.each([
    "https://other.test/EST-42",
    "http://burnlite.test:8443/EST-42",
    "https://burnlite.test:8443/projects",
    "https://burnlite.test:8443/EST-42/edit",
    "https://burnlite.test:8443/project/0b7c6c1e?item=not-a-key",
  ])("rejects %s", (url) => expect(parseTicketKey(burnlite, url, document)).toBeNull())

  it("rejects a drawer key the provider's pattern does not accept", () => {
    document.body.innerHTML = `<div data-testid="task-drawer"><span data-testid="item-key">est-9</span></div>`
    expect(parseTicketKey(burnlite, "https://burnlite.test:8443/project/0b7c6c1e", document)).toBeNull()
  })
})

describe("parseTicketKey for a Burnlite milestone", () => {
  it("reads the key from the open milestone drawer", () => {
    document.body.innerHTML = `<div data-testid="milestone-drawer"><span data-testid="item-key">EST-3</span></div>`
    expect(parseTicketKey(burnlite, "https://burnlite.test:8443/project/0b7c6c1e", document)).toBe("EST-3")
  })
})
