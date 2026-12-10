import type { RoomConnection, RoomIn, RoomOut } from "../../lib/knowledgeRooms"

// How long to wait before connecting again after the socket drops.
const RECONNECT_AFTER = 1000

export interface RoomSocketHandlers {
  // url is the socket's address now: from the version the editor has.
  url: () => string
  onOpen: () => void
  onMessage: (msg: RoomOut) => void
  onConnection: (state: RoomConnection) => void
  // exists says whether the room is still open, asked when the socket
  // could not connect: a room closed meanwhile refuses it before it opens.
  exists: () => Promise<boolean>
}

// RoomSocket is an editor's connection to its room, connected again a
// second after it drops, until the room closes or the editor stops it.
export class RoomSocket {
  private socket: WebSocket | null = null
  private stopped = false
  private retry: ReturnType<typeof setTimeout> | undefined
  private readonly handlers: RoomSocketHandlers

  constructor(handlers: RoomSocketHandlers) {
    this.handlers = handlers
    this.connect(true)
  }

  get open(): boolean {
    return !this.stopped && this.socket?.readyState === WebSocket.OPEN
  }

  // send sends a message and says whether it went.
  send(msg: RoomIn): boolean {
    if (!this.open) return false
    this.socket!.send(JSON.stringify(msg))
    return true
  }

  sendAudio(pcm: ArrayBuffer): void {
    if (this.open) this.socket!.send(pcm)
  }

  // stop closes the socket for good; nothing it receives after is handled.
  stop(): void {
    this.stopped = true
    clearTimeout(this.retry)
    const socket = this.socket
    if (socket) {
      socket.onopen = socket.onmessage = socket.onclose = null
      socket.close()
    }
  }

  private closed(): void {
    this.stop()
    this.handlers.onConnection("closed")
  }

  private connect(first: boolean): void {
    this.handlers.onConnection(first ? "connecting" : "reconnecting")
    const socket = new WebSocket(this.handlers.url())
    socket.binaryType = "arraybuffer"
    this.socket = socket
    let opened = false
    socket.onopen = () => {
      if (this.stopped) return
      opened = true
      this.handlers.onConnection("live")
      this.handlers.onOpen()
    }
    socket.onmessage = event => {
      if (this.stopped) return
      let msg: RoomOut
      try {
        msg = JSON.parse(String(event.data))
      } catch {
        // codeeval-ignore lost-errors/empty-handler: the room only sends JSON; a frame that is not is no message to act on
        return
      }
      if (msg.type === "closed") {
        this.closed()
        return
      }
      this.handlers.onMessage(msg)
    }
    socket.onclose = () => {
      if (this.stopped) return
      this.handlers.onConnection("reconnecting")
      const again = () => { if (!this.stopped) this.retry = setTimeout(() => this.connect(false), RECONNECT_AFTER) }
      if (opened) {
        again()
        return
      }
      this.handlers.exists()
        .then(exists => { if (!this.stopped) { if (exists) again(); else this.closed() } })
        // codeeval-ignore lost-errors/error-to-success: a room that cannot be asked about may still be open; connecting again shows Reconnecting until it can
        .catch(again)
    }
  }
}
