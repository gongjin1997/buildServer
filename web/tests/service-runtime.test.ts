import { describe, expect, it } from 'vitest'
import { podStatus, workloadStatus } from '../src/domain/runtime'

describe('按 Kubernetes 对象解释运行状态', () => {
  it('区分 DaemonSet 节点、Deployment 零副本和等待上报', () => {
    const w = {kind:'DaemonSet',metadata:{generation:2},status:{observedGeneration:2,desiredNumberScheduled:3,numberReady:3,numberAvailable:3,updatedNumberScheduled:3}}
    expect(workloadStatus(w).metrics[0]).toEqual(['目标节点',3])
    expect(workloadStatus(w).state.label).toBe('已就绪')
    expect(workloadStatus({...w,metadata:{generation:3}}).state.label).toBe('等待集群上报')
    expect(workloadStatus({kind:'Deployment',spec:{replicas:0},status:{observedGeneration:1}}).state.label).toBe('已缩容至零')
    expect(workloadStatus({kind:'DaemonSet'}).metrics[0][1]).toBeUndefined()
  })
  it('展示容器等待原因和实际就绪门禁', () => {
    const pod={spec:{containers:[{name:'app'}]},status:{phase:'Running',containerStatuses:[{ready:false,restartCount:4,state:{waiting:{reason:'CrashLoopBackOff'}}}]}}
    expect(podStatus(pod)).toMatchObject({ready:0,total:1,restarts:4,state:{label:'容器反复重启',reason:'CrashLoopBackOff'}})
    expect(podStatus({spec:pod.spec,status:{phase:'Running',conditions:[{type:'Ready',status:'False'}],containerStatuses:[{ready:true}]}}).state.label).toBe('运行中，未就绪')
  })
})
