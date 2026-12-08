import { onBeforeUnmount, reactive, watchEffect } from 'vue'

/**
 * What the page shown in the layout's page frame asks of the frame: the environment workspace takes tighter padding,
 * one-screen environment pages and the build page take exactly the frame's height. Pages declare it here and
 * BasicLayout turns it into classes on the frame. (The frame cannot look at its page from the style sheet: Edge and
 * Chrome before version 105 lack the :has selector.)
 */
export interface PageFrameState { environment: boolean; fill: boolean; build: boolean }

const idle: PageFrameState = { environment: false, fill: false, build: false }
export const pageFrame = reactive<PageFrameState>({ ...idle })

export function usePageFrame(state: () => Partial<PageFrameState>) {
  const stop = watchEffect(() => Object.assign(pageFrame, idle, state()))
  onBeforeUnmount(() => {
    stop()
    Object.assign(pageFrame, idle)
  })
}
