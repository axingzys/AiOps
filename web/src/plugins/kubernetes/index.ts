import type { Plugin, PluginMenuConfig, PluginRouteConfig } from '../types'
import { pluginManager } from '../manager'

const loadLoggingWorkbench = () => import('@/views/kubernetes/logging-workbench/LoggingWorkbench.vue')
const loadTracingWorkbench = () => import('@/views/kubernetes/tracing-workbench/TracingWorkbench.vue')
const loadTrafficGovernanceWorkbench = () => import('@/views/kubernetes/network-components/TrafficGovernanceWorkbench.vue')

/**
 * Kubernetes 容器管理插件
 * 提供集群管理、节点管理、工作负载、命名空间等完整功能
 */
class KubernetesPlugin implements Plugin {
  name = 'kubernetes'
  description = 'Kubernetes容器管理平台,提供集群管理、节点管理、工作负载、命名空间等完整功能'
  version = '1.0.0'
  author = 'J'

  /**
   * 安装插件
   */
  async install() {
    // 在这里可以进行一些初始化操作
    // 例如: 注册全局组件、配置等
  }

  /**
   * 卸载插件
   */
  async uninstall() {
    // 清理插件创建的资源
  }

  /**
   * 获取插件菜单配置
   */
  getMenus(): PluginMenuConfig[] {
    const parentPath = '/kubernetes'

    return [
      {
        name: '容器管理',
        path: parentPath,
        icon: 'Platform',
        sort: 100,
        hidden: false,
        parentPath: '',
      },
      {
        name: '集群管理',
        path: '/kubernetes/clusters',
        icon: 'OfficeBuilding',
        sort: 1,
        hidden: false,
        parentPath: parentPath,
      },
      { name: '资源探索', path: '/kubernetes/explorer', icon: 'Search', sort: 1.5, hidden: false, parentPath },
      { name: '应用与故障证据', path: '/kubernetes/applications', icon: 'Connection', sort: 1.6, hidden: false, parentPath },
      {
        name: '节点管理',
        path: '/kubernetes/nodes',
        icon: 'Monitor',
        sort: 2,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '命名空间',
        path: '/kubernetes/namespaces',
        icon: 'FolderOpened',
        sort: 3,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '工作负载',
        path: '/kubernetes/workloads',
        icon: 'Tools',
        sort: 4,
        hidden: false,
        parentPath: parentPath,
      },
      { name: '日志查询', path: '/kubernetes/logging', icon: 'Document', sort: 5, hidden: false, parentPath },
      { name: '链路追踪', path: '/kubernetes/tracing', icon: 'Connection', sort: 5.1, hidden: false, parentPath },
      {
        name: '网络管理',
        path: '/kubernetes/network',
        icon: 'Connection',
        sort: 6,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '配置管理',
        path: '/kubernetes/config',
        icon: 'Document',
        sort: 7,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '存储管理',
        path: '/kubernetes/storage',
        icon: 'Files',
        sort: 8,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '访问控制',
        path: '/kubernetes/access',
        icon: 'Lock',
        sort: 9,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '终端审计',
        path: '/kubernetes/audit',
        icon: 'View',
        sort: 10,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '应用诊断',
        path: '/kubernetes/application-diagnosis',
        icon: 'Cpu',
        sort: 11,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '集群巡检',
        path: '/kubernetes/cluster-inspection',
        icon: 'DocumentChecked',
        sort: 12,
        hidden: false,
        parentPath: parentPath,
      },
    ]
  }

  /**
   * 获取插件路由配置
   */
  getRoutes(): PluginRouteConfig[] {
    return [
      {
        path: '/kubernetes',
        name: 'Kubernetes',
        component: () => import('@/views/kubernetes/Index.vue'),
        meta: { title: 'Kubernetes管理' },
        children: [
          {
            path: 'applications', name: 'K8sApplications',
            component: () => import('@/views/kubernetes/Applications.vue'),
            meta: { title: '应用与故障证据', activeMenu: '/kubernetes/applications' },
          },
          {
            path: 'explorer',
            name: 'K8sResourceExplorer',
            component: () => import('@/views/kubernetes/ResourceExplorer.vue'),
            meta: { title: '资源探索', activeMenu: '/kubernetes/explorer' },
          },
          {
            path: 'helm',
            name: 'K8sHelmReleases',
            component: () => import('@/views/kubernetes/HelmReleases.vue'),
            meta: { title: 'Helm 应用', activeMenu: '/kubernetes/workloads' },
          },
          {
            path: 'custom-resources',
            name: 'K8sCustomResources',
            redirect: to => ({ path: '/kubernetes/explorer', query: { ...to.query, mode: 'crd' } }),
            meta: { title: '扩展资源 (CRD)', activeMenu: '/kubernetes/explorer' },
          },
          {
            path: 'clusters',
            name: 'K8sClusters',
            component: () => import('@/views/kubernetes/Clusters.vue'),
            meta: { title: '集群管理' },
          },
          {
            path: 'clusters/:id',
            name: 'K8sClusterDetail',
            component: () => import('@/views/kubernetes/ClusterDetail.vue'),
            meta: { title: '集群详情', activeMenu: '/kubernetes/clusters' },
          },
          {
            path: 'nodes',
            name: 'K8sNodes',
            component: () => import('@/views/kubernetes/Nodes.vue'),
            meta: { title: '节点管理' },
          },
          {
            path: 'clusters/:clusterId/nodes/:nodeName',
            name: 'K8sNodeDetail',
            component: () => import('@/views/kubernetes/NodeDetail.vue'),
            meta: { title: '节点详情', activeMenu: '/kubernetes/nodes' },
          },
          {
            path: 'workloads',
            name: 'K8sWorkloads',
            component: () => import('@/views/kubernetes/Workloads.vue'),
            meta: { title: '工作负载' },
          },
          {
            path: 'namespaces',
            name: 'K8sNamespaces',
            component: () => import('@/views/kubernetes/Namespaces.vue'),
            meta: { title: '命名空间' },
          },
          {
            path: 'roles',
            name: 'K8sRoles',
            redirect: { path: '/kubernetes/access', query: { tab: 'advanced' } },
            meta: { title: '高级 RBAC', activeMenu: '/kubernetes/access' },
          },
          {
            path: 'network',
            name: 'K8sNetwork',
            component: () => import('@/views/kubernetes/Network.vue'),
            meta: { title: '网络管理' },
          },
          {
            path: 'network/traffic-governance',
            name: 'K8sTrafficGovernance',
            component: loadTrafficGovernanceWorkbench,
            meta: {
              title: '入口流量治理',
              activeMenu: '/kubernetes/network',
              readOnly: true,
            },
          },
          {
            path: 'tracing',
            name: 'K8sTracingWorkbench',
            component: loadTracingWorkbench,
            meta: { title: '链路追踪', activeMenu: '/kubernetes/tracing', readOnly: true },
          },
          {
            path: 'logging',
            name: 'K8sLoggingWorkbench',
            component: loadLoggingWorkbench,
            meta: {
              title: '日志查询',
              activeMenu: '/kubernetes/logging',
              readOnly: true,
            },
          },
          {
            path: 'config',
            name: 'K8sConfig',
            component: () => import('@/views/kubernetes/Config.vue'),
            meta: { title: '配置管理' },
          },
          {
            path: 'storage',
            name: 'K8sStorage',
            component: () => import('@/views/kubernetes/Storage.vue'),
            meta: { title: '存储管理' },
          },
          {
            path: 'access',
            name: 'K8sAccess',
            component: () => import('@/views/kubernetes/Access.vue'),
            meta: { title: '访问控制' },
          },
          {
            path: 'audit',
            name: 'K8sAudit',
            component: () => import('@/views/kubernetes/Audit.vue'),
            meta: { title: '终端审计' },
          },
          {
            path: 'application-diagnosis',
            name: 'K8sApplicationDiagnosis',
            component: () => import('@/views/kubernetes/ApplicationDiagnosis.vue'),
            meta: { title: '应用诊断' },
          },
          {
            path: 'cluster-inspection',
            name: 'K8sClusterInspection',
            component: () => import('@/views/kubernetes/ClusterInspection.vue'),
            meta: { title: '集群巡检' },
          },

        ],
    },
  ]
  }
}

// 创建并注册插件实例
const plugin = new KubernetesPlugin()
pluginManager.register(plugin)

export default plugin
