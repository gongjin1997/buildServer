import { shallowRef } from 'vue'
import { api } from '@/api/http'

interface LogChunk { text?: string; offset?: number; size?: number; has_more?: boolean }

export const visibleLogLimit = 512 * 1024
const chunkBytes = 256 * 1024

// createLogTail follows a growing log through the paged /log endpoint. Only the last visibleLogLimit characters
// are kept, so a long log that is opened late jumps straight to its tail instead of downloading every chunk
// first (OLD-FE-05). pull() reports whether more of the log is already waiting.
export function createLogTail(limit = visibleLogLimit) {
  const text = shallowRef('')
  const trimmed = shallowRef(false)
  let offset = 0

  function reset() {
    text.value = ''
    trimmed.value = false
    offset = 0
  }

  async function pull(url: string, signal?: AbortSignal): Promise<boolean> {
    const previous = offset
    let chunk = await api.get<LogChunk>(url, { offset }, signal)
    if (signal?.aborted) return false
    let jumped = false
    const end = typeof chunk.offset === 'number' ? chunk.offset : previous
    if (previous === 0 && typeof chunk.size === 'number' && chunk.size - end > limit) {
      chunk = await api.get<LogChunk>(url, { offset: chunk.size - limit }, signal)
      if (signal?.aborted) return false
      jumped = true
    }
    const next = typeof chunk.offset === 'number' ? chunk.offset : previous
    let incoming = chunk.text || ''
    if (jumped) {
      // The jump may land inside a line or a character: start at the next full line.
      const newline = incoming.indexOf('\n')
      incoming = newline >= 0 ? incoming.slice(newline + 1) : incoming
    }
    const restarted = next < previous
    const combined = (restarted || jumped ? '' : text.value) + incoming
    trimmed.value = jumped || (!restarted && trimmed.value) || combined.length > limit
    text.value = combined.slice(-limit)
    offset = next
    return chunk.has_more === true || (chunk.has_more === undefined && next - previous >= chunkBytes)
  }

  return { text, trimmed, pull, reset }
}

// Delay before the next poll: catch up at once while chunks are waiting.
export const catchUpDelay = 50
