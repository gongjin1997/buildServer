// Browser storage can be disabled or full; preferences are best-effort and must never break a page (OLD-FE-15).
export const safeStorage = {
  get(key: string): string | null {
    try {
      return window.localStorage.getItem(key)
    } catch {
      return null
    }
  },
  set(key: string, value: string) {
    try {
      window.localStorage.setItem(key, value)
    } catch {
      /* preference not kept */
    }
  },
}
