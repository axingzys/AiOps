import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import { pluginManager } from '@/plugins/manager'
import { usePermissionStore } from '@/stores/permission'
import { canEnterRoute, withPluginRoutePermissions } from './permission'

const router = createRouter({
  history: createWebHistory(),
  routes: [
 {path:'/status-domain',component:()=>import('@/views/monitor/PublicStatus.vue'),meta:{public:true}},
  {path: '/status/:slug',name:'PublicAvailabilityStatus',component:()=>import('@/views/monitor/PublicStatus.vue'),meta:{title:'服务状态',public:true}},
    {
      path: '/login',
      name: 'Login',
      component: () => import('@/views/Login.vue'),
      meta: { title: '登录' }
    },
    {
      path: '/mfa/verify',
      name: 'MFAVerify',
      component: () => import('@/views/auth/MFAVerify.vue'),
      meta: { title: 'MFA验证', public: true }
    },
    {
      path: '/mfa/setup',
      name: 'MFASetup',
      component: () => import('@/views/auth/MFASetup.vue'),
      meta: { title: '绑定两步验证', public: true }
    },
    {
      path: '/',
      name: 'Layout',
      component: () => import('@/views/Layout.vue'),
      redirect: '/dashboard',
      children: [
        {
          path: 'dashboard',
          name: 'Dashboard',
          component: () => import('@/views/Dashboard.vue'),
          meta: { title: '首页' }
        },
        {
          path: 'access-denied',
          name: 'AccessDenied',
          component: () => import('@/views/NoPermission.vue'),
          meta: { title: '访问受限' }
        },
        {
          path: 'users',
          name: 'Users',
          component: () => import('@/views/system/Users.vue'),
          meta: { title: '用户管理', permissionCodes: ['users'] }
        },
        {
          path: 'roles',
          name: 'Roles',
          component: () => import('@/views/system/Roles.vue'),
          meta: { title: '角色管理', permissionCodes: ['roles'] }
        },
        {
          path: 'menus',
          name: 'Menus',
          component: () => import('@/views/system/Menus.vue'),
          meta: { title: '菜单管理', permissionCodes: ['menus'] }
        },
        {
          path: 'dept-info',
          name: 'DeptInfo',
          component: () => import('@/views/system/DeptInfo.vue'),
          meta: { title: '部门信息', permissionCodes: ['dept-info'] }
        },
        {
          path: 'position-info',
          name: 'PositionInfo',
          component: () => import('@/views/system/PositionInfo.vue'),
          meta: { title: '岗位信息', permissionCodes: ['position-info'] }
        },
        {
          path: 'system-config',
          name: 'SystemConfig',
          component: () => import('@/views/system/SystemConfig.vue'),
          meta: { title: '系统配置', permissionCodes: ['system-config'] }
        },
        {
          path: 'mfa-settings',
          name: 'MFASettings',
          component: () => import('@/views/system/MFASettings.vue'),
          meta: { title: '两步验证' }
        },
        {
          path: 'audit/operation-logs',
          name: 'OperationLogs',
          component: () => import('@/views/audit/OperationLogs.vue'),
          meta: { title: '操作日志', permissionCodes: ['operation-logs'] }
        },
        {
          path: 'audit/login-logs',
          name: 'LoginLogs',
          component: () => import('@/views/audit/LoginLogs.vue'),
          meta: { title: '登录日志', permissionCodes: ['login-logs'] }
        },
        {
          path: 'audit/data-logs',
          name: 'DataLogs',
          component: () => import('@/views/audit/DataLogs.vue'),
          meta: { title: '数据日志', anyPermissionCode: ['data-logs', 'platform:administer'] }
        },
        {
          path: 'audit/database-operations',
          name: 'AuditDatabaseOperations',
          component: () => import('@/views/audit/DatabaseOperations.vue'),
          meta: { title: '数据库操作', permissionCodes: ['database:audit:view'] }
        },
        {
          path: 'monitor/databases',
          name: 'MonitorDatabases',
          component: () => import('@/views/monitor/DatabaseMonitoring.vue'),
          meta: { title: '中间件监控', permissionCodes: ['database:instance:view', 'database:diagnosis:view'] }
        },
        {
          path: 'monitor/network-devices',
          name: 'MonitorNetworkDevices',
          component: () => import('@/views/monitor/NetworkDeviceMonitoring.vue'),
          meta: { title: '网络设备监控', permissionCodes: ['network_device_monitoring'] }
        },
        {
          path: 'asset/hosts',
          name: 'AssetHosts',
          component: () => import('@/views/asset/Hosts.vue'),
          meta: { title: '主机管理', permissionCodes: ['host-management'] }
        },
        {
          path: 'asset/hosts/:id',
          name: 'AssetHostDetail',
          component: () => import('@/views/asset/HostDetail.vue'),
          meta: { title: '主机采集详情', activeMenu: '/asset/hosts', permissionCodes: ['host-management'] }
        },
        {
          path: 'asset/network-devices',
          name: 'AssetNetworkDevices',
          component: () => import('@/views/asset/NetworkDevices.vue'),
          meta: { title: '网络设备', permissionCodes: ['asset_network_devices'] }
        },
        {
          path: 'asset/network-devices/:id',
          name: 'AssetNetworkDeviceDetail',
          component: () => import('@/views/asset/network-device/NetworkDeviceWorkbench.vue'),
          meta: {
            title: '网络设备详情',
            activeMenu: '/asset/network-devices',
            anyPermissionCode: ['asset_network_devices', 'network_device_monitoring']
          }
        },
        {
          path: 'asset/network-devices/:id/configuration',
          name: 'AssetNetworkDeviceConfiguration',
          redirect: to => ({
            name: 'AssetNetworkDeviceDetail',
            params: { id: to.params.id },
            query: { ...to.query, tab: 'config' }
          }),
          meta: { title: '防火墙配置', activeMenu: '/asset/network-devices', permissionCodes: ['asset_network_devices', 'asset:network-device:manage'] }
        },
        {
          path: 'asset/host-inspections',
          name: 'AssetHostInspections',
          component: () => import('@/views/asset/host-inspection/ReportList.vue'),
          meta: { title: '主机巡检', permissionCodes: ['asset_host_inspections'] }
        },
        {
          path: 'asset/host-inspections/tasks/:kind(report|batch)/:id',
          name: 'AssetHostInspectionTask',
          component: () => import('@/views/asset/host-inspection/TaskDetail.vue'),
          meta: { title: '巡检任务详情', activeMenu: '/asset/host-inspections', permissionCodes: ['asset_host_inspections'] }
        },
        {
          path: 'asset/connections',
          name: 'AssetConnections',
          component: () => import('@/views/asset/ConnectionWorkspace.vue'),
          meta: { title: '连接工作台', permissionCodes: ['host-management'] }
        },
        {
          path: 'asset/credentials',
          name: 'AssetCredentials',
          component: () => import('@/views/asset/Credentials.vue'),
          meta: { title: '凭据中心', permissionCodes: ['credential:view'] }
        },
        {
          path: 'asset/cloud-accounts',
          name: 'AssetCloudAccounts',
          component: () => import('@/views/asset/CloudAccounts.vue'),
          meta: { title: '云账号管理', permissionCodes: ['cloud-accounts'] }
        },
        {
          path: 'asset/cloud-billing',
          name: 'AssetCloudBilling',
          component: () => import('@/views/asset/CloudBilling.vue'),
          meta: { title: '云费用管理', permissionCodes: ['asset:billing:view'] }
        },
        {
          path: 'asset/virtualization',
          name: 'AssetVirtualization',
          component: () => import('@/views/asset/VirtualizationPlatforms.vue'),
          meta: { title: '虚拟化平台', permissionCodes: ['platform:administer'] }
        },
        {
          path: 'asset/databases',
          name: 'AssetDatabases',
          component: () => import('@/views/asset/DatabaseManagement.vue'),
          meta: { title: '数据库管理', permissionCodes: ['database:instance:view'] }
        },
        {
          path: 'asset/terminal-audit',
          name: 'AssetTerminalAudit',
          component: () => import('@/views/asset/TerminalAudit.vue'),
          meta: { title: '会话审计', permissionCodes: ['asset_terminal_audit'] }
        },
        {
          path: 'asset/groups',
          name: 'AssetGroups',
          redirect: { path: '/asset/hosts' },
          meta: { title: '资产分组管理', anyPermissionCode: ['host-management', 'business-group'] }
        },
        {
          path: 'asset/permissions',
          name: 'AssetPermissions',
          redirect: { path: '/roles', query: { view: 'resources', domain: 'hosts' } },
          meta: { title: '权限配置', anyPermissionCode: ['roles', 'asset_permission'] }
        },
        {
          path: 'profile',
          name: 'Profile',
          component: () => import('@/views/Profile.vue'),
          meta: { title: '个人信息' }
        },
        {
          path: 'terminal',
          name: 'Terminal',
          component: () => import('@/views/asset/Terminal.vue'),
          meta: { title: 'Web终端', hideSidebar: true, fitViewport: true }
        },
        {
          path: 'desktop',
          name: 'Desktop',
          component: () => import('@/views/asset/Desktop.vue'),
          meta: { title: '远程桌面', hideSidebar: true, fitViewport: true }
        },
        {
          path: 'plugin/list',
          name: 'PluginList',
          component: () => import('@/views/plugin/PluginList.vue'),
          meta: { title: '插件列表', permissionCodes: ['plugin-list'] }
        },
        {
          path: 'plugin/install',
          name: 'PluginInstall',
          component: () => import('@/views/plugin/PluginInstall.vue'),
          meta: { title: '插件安装', permissionCodes: ['platform:administer'] }
        },
        {
          path: 'plugin/agents',
          name: 'PluginAgents',
          redirect: { name: 'AssetAgents' },
          meta: { title: 'Agent管理', permissionCodes: ['asset-agents'] }
        },
        {
          path: 'asset/agents',
          name: 'AssetAgents',
          component: () => import('@/views/asset/Agents.vue'),
          meta: { title: 'Agent管理', permissionCodes: ['asset-agents'] }
        },
        // 身份认证模块（暂不开放，如需启用请取消注释）
        // {
        //   path: 'identity/portal',
        //   name: 'IdentityPortal',
        //   component: () => import('@/views/identity/Portal.vue'),
        //   meta: { title: '应用门户' }
        // },
        // {
        //   path: 'identity/sources',
        //   name: 'IdentitySources',
        //   component: () => import('@/views/identity/IdentitySources.vue'),
        //   meta: { title: '身份源管理' }
        // },
        // {
        //   path: 'identity/apps',
        //   name: 'IdentityApps',
        //   component: () => import('@/views/identity/SSOApplications.vue'),
        //   meta: { title: '应用管理' }
        // },
        // {
        //   path: 'identity/credentials',
        //   name: 'IdentityCredentials',
        //   component: () => import('@/views/identity/Credentials.vue'),
        //   meta: { title: '凭证管理' }
        // },
        // {
        //   path: 'identity/permissions',
        //   name: 'IdentityPermissions',
        //   component: () => import('@/views/identity/Permissions.vue'),
        //   meta: { title: '访问策略' }
        // },
        // {
        //   path: 'identity/logs',
        //   name: 'IdentityLogs',
        //   component: () => import('@/views/identity/AuthLogs.vue'),
        //   meta: { title: '认证日志' }
        // }
      ]
    }
  ]
})

// 注册插件路由
export function registerPluginRoutes() {
  // 修改为使用 getInstalled() 以保持与菜单构建的一致性
  const plugins = pluginManager.getInstalled()

  for (const plugin of plugins) {
    if (plugin.getRoutes) {
      const routes = plugin.getRoutes()

      // 添加插件的子路由到 Layout
      routes.forEach(route => {
        router.addRoute('Layout', withPluginRoutePermissions(route) as RouteRecordRaw)
      })
    }
  }
}

// MFA检查缓存（绑定当前会话token，切换账号自动失效）
let mfaCheckCache: { token: string; enforced: boolean; enabled: boolean; timestamp: number } | null = null
const MFA_CACHE_DURATION = 5 * 60 * 1000 // 5分钟缓存

// 更新MFA缓存状态（供外部调用）
export function updateMFACache(enabled: boolean, enforced: boolean = false) {
  mfaCheckCache = {
    token: localStorage.getItem('token') || '',
    enforced,
    enabled,
    timestamp: Date.now()
  }
  // 同步更新localStorage标记
  if (enforced && !enabled) {
    localStorage.setItem('mfa_setup_required', 'true')
  } else {
    localStorage.removeItem('mfa_setup_required')
  }
}

// 清除MFA强制标记（登出时调用）
export function clearMFAFlag() {
  mfaCheckCache = null
  localStorage.removeItem('mfa_setup_required')
}

// 路由守卫
let statusDomainChecked=false
router.beforeEach(async (to, _from, next) => {
  const token = localStorage.getItem('token')
  if(!statusDomainChecked && ['/','/dashboard','/login'].includes(to.path) && !/^localhost$|^[0-9.:]+$/.test(location.hostname)){
    statusDomainChecked=true
    try{const r=await fetch('/api/v1/public/availability/status-domain',{credentials:'omit',signal:AbortSignal.timeout(3000)});if(r.ok&&(await r.json()).code===0){next('/status-domain');return}}catch{}
  }

  // 公开路由（登录页、OAuth回调等）
  if (to.path === '/login' || to.meta.public) {
    if (to.path === '/login' && token) {
      next('/')
    } else {
      next()
    }
    return
  }

  // 访问其他页面，需要检查登录状态
  if (!token) {
    next('/login')
    return
  }

  if (to.name === 'AssetDatabases') {
    const tab = Array.isArray(to.query.tab) ? to.query.tab[0] : to.query.tab
    if (tab === 'diagnosis' || tab === 'audit') {
      next({ name: tab === 'diagnosis' ? 'MonitorDatabases' : 'AuditDatabaseOperations', query: to.query, replace: true })
      return
    }
  }

  // 检查MFA强制设置
  if (to.path !== '/mfa-settings') {
    // 先做同步检查：如果localStorage中有强制MFA标记，立即拦截
    const mfaRequired = localStorage.getItem('mfa_setup_required')
    if (mfaRequired === 'true') {
      next('/mfa-settings?force=true')
      return
    }

    try {
      // 检查缓存是否有效且属于当前会话token
      const now = Date.now()
      if (mfaCheckCache && mfaCheckCache.token === token && (now - mfaCheckCache.timestamp) < MFA_CACHE_DURATION) {
        // 使用缓存数据
        if (mfaCheckCache.enforced && !mfaCheckCache.enabled) {
          localStorage.setItem('mfa_setup_required', 'true')
          next('/mfa-settings?force=true')
          return
        }
      } else {
        // 缓存过期或不存在，重新获取
        const { getMFAPolicy } = await import('@/api/system')
        const { getMFAStatus } = await import('@/api/mfa')

        const [securityConfig, mfaStatus] = await Promise.all([
          getMFAPolicy(),
          getMFAStatus()
        ])

        // 更新缓存
        mfaCheckCache = {
          token,
          enforced: securityConfig.mfaEnforced,
          enabled: mfaStatus.isEnabled,
          timestamp: now
        }

        // 如果系统开启了强制MFA，且用户未启用MFA，则强制跳转到MFA设置页面
        if (securityConfig.mfaEnforced && !mfaStatus.isEnabled) {
          localStorage.setItem('mfa_setup_required', 'true')
          next('/mfa-settings?force=true')
          return
        } else {
          localStorage.removeItem('mfa_setup_required')
        }
      }
    } catch (error) {
      console.error('检查MFA状态失败', error)
      // 如果检查失败但之前已知需要MFA设置，仍然阻止访问
      // （这里mfaRequired已经在上面检查过了，到这里说明之前没有标记，允许通过）
    }
  }

  const permissions = usePermissionStore()
  await permissions.load()
  const currentToken = localStorage.getItem('token')
  if (currentToken !== token) {
    next(currentToken ? { path: to.path, query: to.query, hash: to.hash, replace: true } : '/login')
    return
  }
  if (!canEnterRoute(to.meta, permissions)) {
    next({ name: 'AccessDenied', replace: true })
    return
  }
  next()
})

export async function refreshRouteAccess() {
  if (!localStorage.getItem('token')) return
  const permissions = usePermissionStore()
  const route = router.currentRoute.value
  if (await permissions.load() && route === router.currentRoute.value && !canEnterRoute(route.meta, permissions)) {
    await router.replace({ name: 'AccessDenied' })
  }
}

export default router
