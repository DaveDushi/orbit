/**
 * The "delivered" call of read receipts, at most once per `delayMs`: after each `hello` of the live socket and after a
 * message of someone else (the server moves only DMs with something new).
 */
export function deliveredScheduler(send: () => Promise<void>, delayMs = 1500) {
  let timer: ReturnType<typeof setTimeout> | null = null
  return {
    schedule() {
      if (timer) return
      timer = setTimeout(() => {
        timer = null
        void send().catch(() => undefined)
      }, delayMs)
    },
    cancel() {
      if (timer) clearTimeout(timer)
      timer = null
    },
  }
}
