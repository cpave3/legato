import type { RoomConnection, RoomIn, RoomOut } from "../../lib/knowledgeRooms"

// How long to wait before connecting again after the socket drops.
const RECONNECT_AFTER = 1000

export interface RoomSocketHandlers {
  // url is the socket's address now: from the version the editor has.
  url: () => string
  onOpen: () => void
  onMessage: (msg: RoomOut) => void
  onConnection: (state: RoomConnection) => void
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
    return this.socket?.readyState === WebSocket.OPEN
  }

  send(msg: RoomIn): void {
    if (this.open) this.socket!.send(JSON.stringify(msg))
  }

  sendAudio(pcm: ArrayBuffer): void {
    if (this.open) this.socket!.send(pcm)
  }

  stop(): void {
    this.stopped = true
    clearTimeout(this.retry)
    this.socket?.close()
  }

  private connect(first: boolean): void {
    this.handlers.onConnection(first ? "connecting" : "reconnecting")
    const socket = new WebSocket(this.handlers.url())
    socket.binaryType = "arraybuffer"
    this.socket = socket
    socket.onopen = () => {
      this.handlers.onConnection("live")
      this.handlers.onOpen()
    }
    socket.onmessage = event => {
      let msg: RoomOut
      try {
        msg = JSON.parse(String(event.data))
      } catch {
        // codeeval-ignore lost-errors/empty-handler: the room only sends JSON; a frame that is not is no message to act on
        return
      }
      if (msg.type === "closed") {
        this.stopped = true
        this.handlers.onConnection("closed")
        return
      }
      this.handlers.onMessage(msg)
    }
    socket.onclose = () => {
      if (this.stopped) return
      this.handlers.onConnection("reconnecting")
      this.retry = setTimeout(() => this.connect(false), RECONNECT_AFTER)
    }
  }
}
