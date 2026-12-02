import { stopScratch } from "./scratch"

export default async function globalTeardown() {
  await stopScratch()
}
