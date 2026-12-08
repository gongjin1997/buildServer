// Built-ins the app and Element Plus call that older Chromium-based browsers lack (Edge/Chrome before 92 have no
// `at`, before 93 no Object.hasOwn, before 97 no findLast). Each one is defined only when missing and, like the
// native method, is not enumerable. main.ts imports this module first.
interface Realm {
  Array: ArrayConstructor
  String: StringConstructor
  Object: ObjectConstructor
  Int8Array: Int8ArrayConstructor
}

export function installPolyfills(realm: Realm) {
  const define = (target: object, name: string, value: unknown) => {
    if (!(name in target)) realm.Object.defineProperty(target, name, { value, writable: true, configurable: true })
  }
  const relativeIndex = (length: number, index: number) => {
    const n = Math.trunc(Number(index)) || 0
    return n < 0 ? length + n : n
  }
  function at(this: ArrayLike<unknown>, index: number) {
    const i = relativeIndex(this.length, index)
    return i < 0 || i >= this.length ? undefined : this[i]
  }
  define(realm.Array.prototype, 'at', at)
  define(realm.Object.getPrototypeOf(realm.Int8Array.prototype), 'at', at)
  define(realm.String.prototype, 'at', function (this: string, index: number) {
    const text = String(this)
    const i = relativeIndex(text.length, index)
    return i < 0 || i >= text.length ? undefined : text.charAt(i)
  })
  define(realm.Object, 'hasOwn', (object: object, key: PropertyKey) => realm.Object.prototype.hasOwnProperty.call(realm.Object(object), key))
  define(realm.Array.prototype, 'findLast', function <T>(this: T[], predicate: (value: T, index: number, array: T[]) => unknown, thisArg?: unknown) {
    for (let i = this.length - 1; i >= 0; i--) if (predicate.call(thisArg, this[i], i, this)) return this[i]
    return undefined
  })
  define(realm.Array.prototype, 'findLastIndex', function <T>(this: T[], predicate: (value: T, index: number, array: T[]) => unknown, thisArg?: unknown) {
    for (let i = this.length - 1; i >= 0; i--) if (predicate.call(thisArg, this[i], i, this)) return i
    return -1
  })
}

installPolyfills(globalThis)
