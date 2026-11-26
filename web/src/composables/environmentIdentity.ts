import type { ComputedRef, InjectionKey } from 'vue'

export const environmentIdentityKey: InjectionKey<ComputedRef<{ name: string; code: string } | undefined>> =
  Symbol('environment-identity')
