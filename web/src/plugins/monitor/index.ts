import type { Plugin, PluginMenuConfig, PluginRouteConfig } from '../types'
import { pluginManager } from '../manager'
import { usePermissionStore } from '@/stores/permission'
import './monitorWorkspace.css'
import DomainMonitor from './components/DomainMonitor.vue'
import HostMonitor from './components/HostMonitor.vue'
import AlertChannels from './components/AlertChannels.vue'
import AlertReceivers from './components/AlertReceivers.vue'
import HostAlertRules from './components/HostAlertRules.vue'
import AlertLogs from './components/AlertLogs.vue'
import FileBackupMonitor from './components/FileBackupMonitor.vue'

/**
 * 监控中心插件
 * 提供域名监控、告警管理等功能
 */
class MonitorPlugin implements Plugin {
  name = 'monitor'
  prettyName = '监控中心'
  description = '监控中心插件，提供域名监控、告警管理等功能'
  version = '1.0.0'
  author = 'J'

  /**
   * 安装插件
   */
  async install() {
    // 初始化操作
  }

  /**
   * 卸载插件
   */
  async uninstall() {
    // 清理资源
  }

  /**
   * 获取插件菜单配置
   */
  getMenus(): PluginMenuConfig[] {
    const parentPath = '/monitor'

    return [
      {
        name: '监控中心',
        path: parentPath,
        icon: 'Monitor',
        sort: 20,
        hidden: false,
        parentPath: '',
      },
      {
        name: '监控大盘',
        path: '/monitor/overview',
        icon: 'DataBoard',
        sort: 0,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '智能研判',
        path: '/monitor/aiops',
        icon: 'MagicStick',
        sort: 1,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '主机监控',
        path: '/monitor/hosts',
        icon: 'Monitor',
        sort: 2,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '可用性监控',
        path: '/monitor/domain',
        icon: 'Monitor',
        sort: 3,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '告警通道',
        path: '/monitor/alert-channels',
        icon: 'Bell',
        sort: 4,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '告警接收人',
        path: '/monitor/alert-receivers',
        icon: 'User',
        sort: 5,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '主机告警',
        path: '/monitor/host-alert-rules',
        icon: 'Bell',
        sort: 6,
        hidden: false,
        parentPath: parentPath,
      },
      {
        name: '文件备份监控',
        path: '/monitor/file-backups',
        icon: 'Files',
        sort: 7,
        hidden: false,
        parentPath: parentPath,
      },
      { name: '日志监控', path: '/monitor/application-logs', icon: 'Document', sort: 8, hidden: false, parentPath },
      {
        name: '告警日志',
        path: '/monitor/alert-logs',
        icon: 'Document',
        sort: 9,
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
        path: '/monitor',
        name: 'Monitor',
        component: () => import('./components/MonitorOverview.vue'),
        redirect: () => {
          const permissions = usePermissionStore()
          const candidates = [
            '/monitor/overview',
            '/monitor/aiops',
            '/monitor/hosts',
            '/monitor/domain',
            '/monitor/databases',
            '/monitor/network-devices',
            '/monitor/host-alert-rules',
            '/monitor/file-backups',
            '/monitor/application-logs',
            '/monitor/alert-channels',
            '/monitor/alert-receivers',
            '/monitor/alert-logs',
          ]
          for (const candidate of candidates) {
            if (permissions.allowsNavigation(candidate) || permissions.has('platform:administer')) {
              return candidate
            }
          }
          return '/monitor/overview'
        },
        meta: { title: '监控中心' },
      },
      {
        path: '/monitor/overview',
        name: 'MonitorOverview',
        component: () => import('./components/MonitorOverview.vue'),
        meta: { title: '监控大盘' },
      },
      {
        path: '/monitor/aiops',
        name: 'MonitorAIOpsWorkbench',
        component: () => import('./components/AIOpsWorkbench.vue'),
        meta: { title: '智能研判' },
      },
      {
        path: '/monitor/hosts',
        name: 'HostMonitor',
        component: () => import('./components/HostMonitor.vue'),
        meta: { title: '主机监控' },
      },
      {
        path: '/monitor/domain',
        name: 'DomainMonitor',
        component: () => import('./components/AvailabilityMonitor.vue'),
        meta: { title: '可用性监控' },
      },
      {
        path: '/monitor/alert-channels',
        name: 'AlertChannels',
        component: () => import('./components/AlertChannels.vue'),
        meta: { title: '告警通道' },
      },
      {
        path: '/monitor/alert-receivers',
        name: 'AlertReceivers',
        component: () => import('./components/AlertReceivers.vue'),
        meta: { title: '告警接收人' },
      },
      {
        path: '/monitor/host-alert-rules',
        name: 'HostAlertRules',
        component: () => import('./components/HostAlertRules.vue'),
        meta: { title: '主机告警' },
      },
      {
        path: '/monitor/file-backups',
        name: 'FileBackupMonitor',
        component: () => import('./components/FileBackupMonitor.vue'),
        meta: { title: '文件备份监控' },
      },
      { path: '/monitor/application-logs', name: 'ApplicationLogMonitor', component: () => import('./components/ApplicationLogMonitor.vue'), meta: { title: '日志监控' } },
      {
        path: '/monitor/alert-logs',
        name: 'AlertLogs',
        component: () => import('./components/AlertLogs.vue'),
        meta: { title: '告警日志' },
      },
    ]
  }
}

// 创建并注册插件实例
const plugin = new MonitorPlugin()
pluginManager.register(plugin)

export default plugin
