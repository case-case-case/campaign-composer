/**
 * The server sends at least a comment every 15 seconds. After three missing ones
 * the connection is dead, and the browser may not notice for minutes.
 */
const silence = 45_000

/**
 * Reads server-sent events from the answer to a POST, which EventSource can't
 * send. It returns when the stream ends and throws when the connection breaks.
 */
export async function readEvents(response: Response, onEvent: (name: string, data: unknown) => void): Promise<void> {
  const reader = response.body!.getReader()
  const decoder = new TextDecoder() // keeps half a letter until the rest arrives
  let left = ''
  try {
    for (;;) {
      const { done, value } = await withinLimit(reader.read())
      if (done) return
      left += decoder.decode(value, { stream: true })
      const blocks = left.split('\n\n')
      left = blocks.pop()! // what has no end yet
      for (const block of blocks) dispatch(block, onEvent)
    }
  } catch (error) {
    void reader.cancel().catch(() => {}) // tells the server to stop
    throw error
  }
}

function dispatch(block: string, onEvent: (name: string, data: unknown) => void) {
  let name = ''
  let data = ''
  for (const line of block.split('\n')) {
    if (line.startsWith('event: ')) name = line.slice(7)
    if (line.startsWith('data: ')) data = line.slice(6)
    // A line that starts with a colon is a comment.
  }
  if (name) onEvent(name, JSON.parse(data))
}

async function withinLimit<T>(read: Promise<T>): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined
  const limit = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new Error('the stream has gone silent')), silence)
  })
  try {
    return await Promise.race([read, limit])
  } finally {
    clearTimeout(timer)
  }
}
