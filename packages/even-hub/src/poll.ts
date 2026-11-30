// How often the app reads Legato while it is in front, and while it is not.
// On real glasses the screen going off sends FOREGROUND_EXIT, but waking it
// sends nothing (opening the G2 menu sends FOREGROUND_ENTER), so the app
// cannot wait for the wake: it reads on, as often as the phone page says
// (settings.ts; every POLL_MS unless the operator saves the phone reads), to
// keep what the glasses show on waking fresh, and to retry a page they
// refused to draw. BACKGROUND_POLL_MS is the pace when startGlance is told none.
export const POLL_MS = 5000
export const BACKGROUND_POLL_MS = 30_000

// When Legato is read next.
export class Poll {
  readonly #read: () => Promise<void>
  readonly #screenOffReadMs: () => number | undefined
  #timer: ReturnType<typeof setTimeout> | undefined
  #inFront = true
  // When the last read started, to tell whether what is shown may be stale.
  #readAt = 0

  // `read` asks for a read in its turn, which runs through `reading`.
  constructor(read: () => Promise<void>, screenOffReadMs: () => number | undefined) {
    this.#read = read
    this.#screenOffReadMs = screenOffReadMs
  }

  // Does a read, and sets the next one whatever went wrong this time.
  async reading(work: () => Promise<void>): Promise<void> {
    clearTimeout(this.#timer)
    this.#readAt = Date.now()
    try {
      await work()
    } finally {
      this.#schedule()
    }
  }

  screenOff(): void {
    this.#inFront = false
    clearTimeout(this.#timer)
    this.#schedule()
  }

  screenOn(): void {
    this.#inFront = true
    void this.#read()
  }

  // Waking the screen sends nothing, so anything else the glasses send (a
  // press, a scroll) says the operator is looking: reading goes back to every
  // POLL_MS, at once when the last read is older than that.
  looked(): void {
    if (this.#inFront) return
    this.#inFront = true
    clearTimeout(this.#timer)
    if (Date.now() - this.#readAt >= POLL_MS) void this.#read()
    else this.#schedule()
  }

  // The next read: soon while in front, as the phone page says while not.
  #schedule(): void {
    const after = this.#inFront ? POLL_MS : this.#screenOffReadMs()
    if (after !== undefined) this.#timer = setTimeout(() => void this.#read(), after)
  }
}
