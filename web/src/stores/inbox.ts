import { defineStore } from 'pinia'
import { ref } from 'vue'

export const useInboxStore = defineStore('swr-v4-inbox', () => {
  const approvalCount = ref(0)
  const updatedAt = ref(0)

  function setApprovalCount(count: number) {
    if (Number.isFinite(count) && count >= 0) {
      approvalCount.value = count
      updatedAt.value = Date.now()
    }
  }

  function isFresh(withinMs = 10_000) {
    return updatedAt.value > 0 && Date.now() - updatedAt.value < withinMs
  }

  function reset() {
    approvalCount.value = 0
    updatedAt.value = 0
  }

  return { approvalCount, updatedAt, setApprovalCount, isFresh, reset }
})
