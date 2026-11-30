import { onBeforeUnmount, onMounted, ref } from 'vue'

// useRevealedSecrets keeps plaintext a user chose to reveal for a limited time. Values disappear after the
// timeout, when the tab is hidden, on hide()/hideAll() and on unmount, so they do not linger on a shared screen
// (OLD-FE-11).
export function useRevealedSecrets(seconds = 60) {
  const values = ref<Record<number, string>>({})
  const timers = new Map<number, ReturnType<typeof setTimeout>>()

  function hide(id: number) {
    clearTimeout(timers.get(id))
    timers.delete(id)
    if (id in values.value) {
      const next = { ...values.value }
      delete next[id]
      values.value = next
    }
  }
  function hideAll() {
    timers.forEach(clearTimeout)
    timers.clear()
    values.value = {}
  }
  function show(id: number, value: string) {
    values.value = { ...values.value, [id]: value }
    clearTimeout(timers.get(id))
    timers.set(id, setTimeout(() => hide(id), seconds * 1000))
  }
  function onVisibility() {
    if (document.visibilityState === 'hidden') hideAll()
  }
  onMounted(() => document.addEventListener('visibilitychange', onVisibility))
  onBeforeUnmount(() => {
    document.removeEventListener('visibilitychange', onVisibility)
    hideAll()
  })
  return { values, show, hide, hideAll }
}
