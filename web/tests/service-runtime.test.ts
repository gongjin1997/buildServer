// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { podStatus, workloadStatus } from '../src/domain/runtime'
import ServiceRuntime from '../src/components/ServiceRuntime.vue'

describe('按 Kubernetes 对象解释运行状态', () => {
  it('区分 DaemonSet 节点、Deployment 零副本和等待上报', () => {
    const w = {kind:'DaemonSet',metadata:{generation:2},status:{observedGeneration:2,desiredNumberScheduled:3,numberReady:3,numberAvailable:3,updatedNumberScheduled:3}}
    expect(workloadStatus(w).metrics[0]).toEqual(['目标节点',3])
    expect(workloadStatus(w).state.label).toBe('已就绪')
    expect(workloadStatus({...w,metadata:{generation:3}}).state.label).toBe('等待集群上报')
    expect(workloadStatus({kind:'Deployment',spec:{replicas:0},status:{observedGeneration:1}}).state.label).toBe('已缩容至零')
    expect(workloadStatus({kind:'DaemonSet'}).metrics[0][1]).toBeUndefined()
  })
  it('展示容器等待原因、镜像、上次退出原因与工作负载故障详情', () => {
    const pod = {
      metadata: { name: 'orders-0', creationTimestamp: new Date(Date.now() - 120000).toISOString() },
      spec: { containers: [{ name: 'app', image: 'registry.example/team/orders:1.0.0' }] },
      status: {
        phase: 'Running',
        containerStatuses: [{
          ready: false,
          restartCount: 4,
          image: 'registry.example/team/orders:1.0.0',
          state: { waiting: { reason: 'CrashLoopBackOff' } },
          lastState: { terminated: { reason: 'OOMKilled' } },
        }],
      },
    }
    expect(podStatus(pod)).toMatchObject({
      ready: 0,
      total: 1,
      restarts: 4,
      images: ['registry.example/team/orders:1.0.0'],
      lastTerminated: '内存超限（OOMKilled）',
      state: { label: '容器反复重启', reason: 'CrashLoopBackOff' },
    })
    expect(podStatus({ spec: pod.spec, status: { phase: 'Running', conditions: [{ type: 'Ready', status: 'False' }], containerStatuses: [{ ready: true }] } }).state.label).toBe('运行中，未就绪')
    const failed = workloadStatus({
      kind: 'Deployment',
      metadata: { generation: 2 },
      spec: { replicas: 2 },
      status: {
        observedGeneration: 2,
        conditions: [{ type: 'Progressing', status: 'False', reason: 'ProgressDeadlineExceeded', message: 'ReplicaSet timed out' }],
      },
    })
    expect(failed.state).toMatchObject({ label: '工作负载异常', reason: 'ProgressDeadlineExceeded', detail: 'ReplicaSet timed out' })
  })

  it('ServiceRuntime 展示访问入口与路由告警', () => {
    const wrapper = mount(ServiceRuntime, {
      props: {
        loading: false,
        error: '',
        errorCode: '',
        updated: '2026-11-26 10:00:00',
        runtime: {
          namespace: 'qa',
          deployment: { kind: 'Deployment', metadata: { name: 'orders', generation: 1 }, spec: { replicas: 1 }, status: { observedGeneration: 1, readyReplicas: 1, availableReplicas: 1, updatedReplicas: 1 } },
          pods: [],
          events: [],
          access_points: [
            { kind: 'Service', name: 'orders-svc', type: 'ClusterIP', target: 'orders-svc.qa.svc:8080' },
            { kind: 'Ingress', name: 'orders-ing', target: 'orders.example.com/api' },
          ],
          ingresses_error: '部分路由读取受限',
        },
      },
      global: { plugins: [ElementPlus] },
    })
    try {
      expect(wrapper.text()).toContain('访问入口与路由')
      expect(wrapper.text()).toContain('orders-svc.qa.svc:8080')
      expect(wrapper.text()).toContain('orders.example.com/api')
      expect(wrapper.text()).toContain('部分路由读取受限')
    } finally {
      wrapper.unmount()
    }
  })
})
