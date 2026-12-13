<template>
  <el-container class="layout-container" :class="{ 'is-viewport-workspace': fitViewport }">
    <el-aside
      v-if="!hideSidebar && (!isMobile || mobileSidebarOpen)"
      id="primary-navigation"
      :role="isMobile ? 'dialog' : undefined"
      :aria-modal="isMobile ? 'true' : undefined"
      :aria-label="isMobile ? '主导航' : undefined"
      :tabindex="isMobile ? -1 : undefined"
      :width="sidebarWidth"
      :class="{
        'is-collapsed': menuCollapsed,
        'is-mobile': isMobile
      }"
    >
      <div class="logo">
        <!-- 始终显示文字Logo（系统名称） -->
        <span v-if="!menuCollapsed" class="logo-text">
          <span class="logo-ops">{{ systemNameFirst }}</span><span class="logo-hub">{{ systemNameSecond }}</span>
        </span>
        <span v-else class="logo-compact" aria-label="Ops Center">OC</span>
      </div>

      <el-menu
        :default-active="activeMenu"
        class="el-menu-vertical"
        router
        :unique-opened="true"
        :collapse="menuCollapsed"
        :collapse-transition="false"
        background-color="#001529"
        text-color="#fff"
        active-text-color="#fff"
        @select="handleMenuSelect"
      >
        <template v-for="menu in menuList" :key="menu.ID">
          <!-- 有子菜单的情况 -->
          <el-sub-menu
            v-if="menu.children && menu.children.length > 0"
            :index="String(menu.ID)"
            :class="{ 'menu-disabled': menu.status === 0 }"
            :aria-label="menu.name"
          >
            <template #title>
              <el-icon><component :is="getIcon(menu.icon)" /></el-icon>
              <span>{{ menu.name }}</span>
            </template>
            <el-menu-item
              v-for="subMenu in menu.children"
              :key="subMenu.ID"
              :index="subMenu.status === 0 ? undefined : subMenu.path"
              :class="{ 'menu-disabled': subMenu.status === 0 }"
              :aria-label="subMenu.name"
            >
              <el-icon><component :is="getIcon(subMenu.icon)" /></el-icon>
              <span>{{ subMenu.name }}</span>
            </el-menu-item>
          </el-sub-menu>

          <!-- 没有子菜单的情况 -->
          <el-menu-item
            v-else
            :index="menu.status === 0 ? undefined : menu.path"
            :class="{ 'menu-disabled': menu.status === 0 }"
            :aria-label="menu.name"
          >
            <el-icon><component :is="getIcon(menu.icon)" /></el-icon>
            <span>{{ menu.name }}</span>
          </el-menu-item>
        </template>
      </el-menu>

      <!-- 用户信息区域 - 放在底部 -->
      <div class="user-section">
        <el-dropdown trigger="click" @command="handleUserCommand">
          <div class="user-info-wrapper" :title="menuCollapsed ? (userStore.userInfo?.realName || userStore.userInfo?.username) : ''">
            <div class="user-avatar">
              <el-avatar :size="40" :src="avatarUrl" :key="userStore.avatarTimestamp">
                <el-icon><UserFilled /></el-icon>
              </el-avatar>
            </div>
            <div class="user-details">
              <div class="user-name">{{ userStore.userInfo?.realName || userStore.userInfo?.username }}</div>
              <div class="user-role">{{ userRoleDisplay }}</div>
            </div>
            <el-icon class="dropdown-icon"><ArrowDown /></el-icon>
          </div>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="profile">
                <el-icon><User /></el-icon>
                <span>个人信息</span>
              </el-dropdown-item>
              <el-dropdown-item command="logout" divided>
                <el-icon><SwitchButton /></el-icon>
                <span>退出登录</span>
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </el-aside>

    <button
      v-if="!hideSidebar && isMobile && mobileSidebarOpen"
      class="sidebar-scrim"
      type="button"
      tabindex="-1"
      aria-label="关闭导航"
      @click="mobileSidebarOpen = false"
    />

    <el-container
      class="layout-content"
      :inert="isMobile && mobileSidebarOpen"
      :aria-hidden="isMobile && mobileSidebarOpen ? 'true' : undefined"
    >
      <el-header v-if="!isWallboard">
        <div class="header-content">
          <el-tooltip v-if="!hideSidebar" :content="sidebarToggleLabel" placement="bottom">
            <el-button
              class="sidebar-toggle"
              text
              circle
              :aria-label="sidebarToggleLabel"
              aria-controls="primary-navigation"
              :aria-expanded="isMobile ? mobileSidebarOpen : !sidebarCollapsed"
              @click="toggleSidebar"
              @keydown.enter.prevent="toggleSidebar"
              @keydown.space.prevent="toggleSidebar"
            >
              <el-icon>
                <Fold v-if="isMobile ? mobileSidebarOpen : !sidebarCollapsed" />
                <Expand v-else />
              </el-icon>
            </el-button>
          </el-tooltip>
          <div class="header-logo">
            <img :src="headerImage" alt="Header" class="header-image" />
          </div>
          <div class="breadcrumb">
            <el-breadcrumb separator="/">
              <el-breadcrumb-item :to="{ path: '/' }">首页</el-breadcrumb-item>
              <el-breadcrumb-item v-if="currentRoute.meta.title && currentRoute.path !== '/dashboard' && currentRoute.meta.title !== '首页'">
                {{ currentRoute.meta.title }}
              </el-breadcrumb-item>
            </el-breadcrumb>
          </div>
          <InvestigationHeaderCapsule v-if="!hasNoPermission && !isInvestigation" />
          <button
            v-if="!hasNoPermission && !isWallboard"
            type="button"
            class="aiops-header-capsule"
            data-testid="aiops-header-chat-btn"
            title="打开 AI 全链路交互式调查对话（支持跨主机只读 SSH、K8s 与数据库排查）"
            @click="openGlobalAIOpsChat"
          >
            <el-icon class="capsule-icon"><MagicStick /></el-icon>
            <span>AI 调查</span>
          </button>
        </div>
      </el-header>

      <InvestigationTabs v-if="!hasNoPermission && isInvestigation && !isWallboard" />

      <el-main :class="{ 'is-viewport-workspace': fitViewport, 'is-wallboard-workspace': isWallboard }">
        <EvidenceContextBanner v-if="!isWallboard" />
        <KubernetesPreferenceBar v-if="!hasNoPermission && !isWallboard" />
        <!-- 无权限时显示无权限页面 -->
        <NoPermission v-if="hasNoPermission" />
        <!-- 有权限时显示正常内容 -->
        <router-view v-else v-slot="{ Component }">
          <KeepAlive :key="investigation.epoch" :include="openSessionNames">
            <component
              :is="sessionComponent(displayedSession.id)"
              v-if="isInvestigation && displayedSession && Component"
              :key="displayedSession.id"
              :page-component="Component"
            />
          </KeepAlive>
          <component :is="Component" v-if="!isInvestigation" />
        </router-view>
      </el-main>
    </el-container>

    <!-- 全局全链路智能研判工作台抽屉 -->
    <AIOpsDiagnosisDrawer />
  </el-container>
</template>

<script setup lang="ts">
import { computed, defineComponent, h, markRaw, nextTick, ref, onMounted, onUnmounted, watch, type Component } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useUserStore } from '@/stores/user'
import { usePermissionStore } from '@/stores/permission'
import { useSystemStore } from '@/stores/system'
import { ElMessage } from 'element-plus'
import NoPermission from '@/views/NoPermission.vue'
import EvidenceContextBanner from '@/components/EvidenceContextBanner.vue'
import KubernetesPreferenceBar from '@/components/KubernetesPreferenceBar.vue'
import InvestigationHeaderCapsule from '@/components/investigation/InvestigationHeaderCapsule.vue'
import InvestigationTabs from '@/components/investigation/InvestigationTabs.vue'
import InvestigationSession from '@/components/investigation/InvestigationSession.vue'
import AIOpsDiagnosisDrawer from '@/components/aiops/AIOpsDiagnosisDrawer.vue'
import { useAIOpsDrawerStore } from '@/stores/aiopsDrawer'
import { investigationKind, useInvestigationWorkspace } from '@/stores/investigationWorkspace'
import {
  HomeFilled,
  User,
  UserFilled,
  OfficeBuilding,
  Menu,
  SwitchButton,
  ArrowDown,
  Platform,
  Setting,
  Document,
  Tools,
  Monitor,
  FolderOpened,
  Connection,
  Share,
  Files,
  Lock,
  View,
  Odometer,
  Tickets,
  List,
  Grid,
  Cloudy,
  Grape,
  House,
  Cpu,
  DocumentChecked,
  DataLine,
  DataAnalysis,
  PieChart,
  Calendar,
  Timer,
  Key,
  Upload,
  Bell,
  VideoPlay,
  DataBoard,
  MagicStick,
  Fold,
  Expand
} from '@element-plus/icons-vue'
import { getUserMenu } from '@/api/menu'

// Header 图片路径（来自 public 文件夹）
const headerImage = '/header.png'

const router = useRouter()
const route = useRoute()
const userStore = useUserStore()
const permissions = usePermissionStore()
const systemStore = useSystemStore()
const aiopsDrawer = useAIOpsDrawerStore()
const openGlobalAIOpsChat = () => {
  aiopsDrawer.openChatOnly()
}
const investigation = useInvestigationWorkspace()
const isInvestigation = computed(() => Boolean(investigationKind(route.path) && investigation.owner))
const displayedSession = computed(() => investigation.tabs.find(tab => tab.id === route.query.workspaceId))
const sessionComponents = new Map<string, Component>()
const sessionName = (id: string) => `Investigation_${id.replace(/-/g, '_')}`
const openSessionNames = computed(() => investigation.tabs.map(tab => sessionName(tab.id)))
function sessionComponent(id: string) {
  if (!sessionComponents.has(id)) {
    sessionComponents.set(id, markRaw(defineComponent({
      name: sessionName(id),
      props: ['pageComponent'],
      setup: props => () => h(InvestigationSession, { sessionId: id, pageComponent: props.pageComponent }),
    })))
  }
  return sessionComponents.get(id)!
}
watch(() => investigation.tabs.map(tab => tab.id), ids => {
  for (const id of sessionComponents.keys()) if (!ids.includes(id)) sessionComponents.delete(id)
})

// 系统名称分割（用于文字Logo显示）
const systemNameFirst = computed(() => {
  const name = systemStore.systemName || 'OpsHub'
  // 尝试智能分割：如果名字有明显的大写字母分隔
  const match = name.match(/^([A-Z][a-z]*)(.*)$/)
  if (match && match[2]) {
    return match[1]
  }
  // 否则取前半部分
  const mid = Math.ceil(name.length / 2)
  return name.substring(0, mid)
})

const systemNameSecond = computed(() => {
  const name = systemStore.systemName || 'OpsHub'
  const match = name.match(/^([A-Z][a-z]*)(.*)$/)
  if (match && match[2]) {
    return match[2]
  }
  const mid = Math.ceil(name.length / 2)
  return name.substring(mid)
})

const activeMenu = computed(() => {
  // 如果路由 meta 中指定了 activeMenu，使用指定的菜单路径
  if (route.meta?.activeMenu) {
    return route.meta.activeMenu as string
  }
  return route.path
})

// 值班大屏沉浸模式
const isWallboard = computed(() => route.query.wallboard === '1')

// 是否隐藏侧边栏
const hideSidebar = computed(() => {
  return route.meta?.hideSidebar === true || isWallboard.value || false
})

const fitViewport = computed(() => route.meta.fitViewport === true)
watch(fitViewport, enabled => {
  document.documentElement.classList.toggle('viewport-workspace', enabled)
}, { immediate: true })

const SIDEBAR_COLLAPSED_KEY = 'opshub.layout.sidebarCollapsed'
const LAPTOP_BREAKPOINT = 1600
const MOBILE_BREAKPOINT = 768

const getInitialSidebarCollapsed = () => {
  if (typeof window === 'undefined') return false
  const saved = window.localStorage.getItem(SIDEBAR_COLLAPSED_KEY)
  if (saved !== null) return saved === 'true'
  return window.innerWidth <= LAPTOP_BREAKPOINT
}

const sidebarCollapsed = ref(getInitialSidebarCollapsed())
const isMobile = ref(typeof window !== 'undefined' && window.innerWidth < MOBILE_BREAKPOINT)
const mobileSidebarOpen = ref(false)
const menuCollapsed = computed(() => !isMobile.value && sidebarCollapsed.value)
const sidebarWidth = computed(() => menuCollapsed.value ? '72px' : '260px')
const sidebarToggleLabel = computed(() => {
  if (isMobile.value) return mobileSidebarOpen.value ? '关闭导航' : '打开导航'
  return sidebarCollapsed.value ? '展开导航' : '收起导航'
})
const hasSidebarPreference = ref(
  typeof window !== 'undefined' && window.localStorage.getItem(SIDEBAR_COLLAPSED_KEY) !== null
)

const toggleSidebar = () => {
  if (isMobile.value) {
    mobileSidebarOpen.value = !mobileSidebarOpen.value
    return
  }
  sidebarCollapsed.value = !sidebarCollapsed.value
  hasSidebarPreference.value = true
  window.localStorage.setItem(SIDEBAR_COLLAPSED_KEY, String(sidebarCollapsed.value))
}

const syncSidebarWithViewport = () => {
  const nextMobile = window.innerWidth < MOBILE_BREAKPOINT
  if (nextMobile !== isMobile.value) mobileSidebarOpen.value = false
  isMobile.value = nextMobile
  if (!hasSidebarPreference.value) {
    sidebarCollapsed.value = window.innerWidth <= LAPTOP_BREAKPOINT
  }
}

const handleMenuSelect = () => {
  if (isMobile.value) mobileSidebarOpen.value = false
}

const mobileSidebarFocusableElements = (): HTMLElement[] => {
  const sidebar = document.getElementById('primary-navigation')
  if (!sidebar) return []
  const candidates = sidebar.querySelectorAll<HTMLElement>([
    'a[href]',
    'button:not([disabled])',
    '[role="menuitem"][tabindex]:not(.menu-disabled)',
    '[tabindex]:not([tabindex="-1"])'
  ].join(','))
  return [...new Set(candidates)].filter(element => (
    element.getClientRects().length > 0 && element.getAttribute('aria-hidden') !== 'true'
  ))
}

const handleLayoutKeydown = (event: KeyboardEvent) => {
  if (!isMobile.value || !mobileSidebarOpen.value) return
  if (event.key === 'Escape') {
    mobileSidebarOpen.value = false
    return
  }
  if (event.key !== 'Tab') return

  const sidebar = document.getElementById('primary-navigation')
  const focusable = mobileSidebarFocusableElements()
  if (!sidebar || focusable.length === 0) {
    event.preventDefault()
    sidebar?.focus()
    return
  }
  const first = focusable[0]
  const last = focusable[focusable.length - 1]
  const active = document.activeElement
  if (event.shiftKey && (active === first || !sidebar.contains(active))) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && (active === last || !sidebar.contains(active))) {
    event.preventDefault()
    first.focus()
  }
}

watch(() => route.fullPath, () => {
  if (isMobile.value) mobileSidebarOpen.value = false
})

watch(mobileSidebarOpen, async (open, wasOpen) => {
  await nextTick()
  if (open) {
    const sidebar = document.getElementById('primary-navigation')
    const activeMenuItem = sidebar?.querySelector<HTMLElement>('.el-menu-item.is-active')
    const target = activeMenuItem ?? mobileSidebarFocusableElements()[0] ?? sidebar
    target?.focus()
  } else if (wasOpen && isMobile.value) {
    document.querySelector<HTMLElement>('.sidebar-toggle')?.focus()
  }
})

// 头像URL - 添加时间戳破坏缓存
const avatarUrl = computed(() => {
  const avatar = userStore.userInfo?.avatar || ''
  if (!avatar) return ''

  // 如果是base64图片，直接返回
  if (avatar.startsWith('data:')) return avatar

  // 添加时间戳参数破坏浏览器缓存（使用 store 中的时间戳）
  const separator = avatar.includes('?') ? '&' : '?'
  return `${avatar}${separator}t=${userStore.avatarTimestamp}`
})

const currentRoute = computed(() => route)

// 获取用户角色显示名称
const userRoleDisplay = computed(() => {
  if (permissions.has('platform:administer')) return '平台管理员'
  return userStore.userInfo?.roles?.[0]?.name || '普通用户'
})

const menuList = ref<any[]>([])
const hasNoPermission = computed(() => permissions.ready && !permissions.navigationKey &&
  !permissions.has('platform:administer') && route.name !== 'AccessDenied' && route.name !== 'MFASettings' && route.name !== 'Profile')

// 图标映射
const iconMap: Record<string, any> = {
  'HomeFilled': HomeFilled,
  'User': User,
  'UserFilled': UserFilled,
  'OfficeBuilding': OfficeBuilding,
  'Menu': Menu,
  'Platform': Platform,
  'Setting': Setting,
  'Document': Document,
  'Tools': Tools,
  'Monitor': Monitor,
  'FolderOpened': FolderOpened,
  'Connection': Connection,
  'Share': Share,
  'Files': Files,
  'Lock': Lock,
  'View': View,
  'Odometer': Odometer,
  'Tickets': Tickets,
  'List': List,
  'Grid': Grid,
  'Cloudy': Cloudy,
  'Grape': Grape,
  'House': House,
  'Cpu': Cpu,
  'DocumentChecked': DocumentChecked,
  'DataLine': DataLine,
  'DataAnalysis': DataAnalysis,
  'PieChart': PieChart,
  'Calendar': Calendar,
  'Timer': Timer,
  'Key': Key,
  'Upload': Upload,
  'Bell': Bell,
  'VideoPlay': VideoPlay,
  'DataBoard': DataBoard,
  'MagicStick': MagicStick
}

// 获取图标组件
const getIcon = (iconName: string) => {
  return iconMap[iconName] || Menu
}

// 构建菜单树
const buildMenuTree = (menus: any[]) => {
  // 只过滤掉不可见的菜单，禁用的菜单仍然显示但标记为禁用状态
  const filteredMenus = menus.filter(menu => {
    const isVisible = menu.visible === undefined || menu.visible === 1

    if (!isVisible) {
    }

    return isVisible
  })

  // 通过code/path/name去重，去掉完全相同的菜单
  const uniqueMenus: any[] = []
  const seenSignatures = new Set<string>()

  for (const menu of filteredMenus) {
    // 生成菜单的唯一标识
    // 对于顶级菜单（parentId=0或parentPath为空），都使用'root'作为parentKey
    let parentKey = 'root'
    if (menu.parentId !== undefined && menu.parentId !== 0) {
      parentKey = `parent_${menu.parentId}`
    } else if (menu.parentPath !== undefined && menu.parentPath !== '' && menu.parentPath !== '/') {
      parentKey = menu.parentPath
    }

    const signature = `${menu.name}_${parentKey}`

    if (seenSignatures.has(signature)) {
      continue
    }
    seenSignatures.add(signature)
    uniqueMenus.push(menu)
  }

  // 创建一个 Map 来快速查找菜单
  const menuMap = new Map()
  // 为系统菜单创建一个path到menu的映射（用于插件菜单查找父菜单）
  const pathToMenuMap = new Map()

  uniqueMenus.forEach(menu => {
    // 统一使用 ID 或 path 作为唯一标识
    const menuId = menu.ID || menu.id || menu.path
    if (!menuId) {
      return
    }

    // 克隆菜单对象,避免修改原始数据，并移除原有的children
    const { children, ...menuWithoutChildren } = menu
    // 不设置 children 属性，只在需要时动态添加
    menuMap.set(menuId, menuWithoutChildren)

    // 为系统菜单添加path映射（用于插件菜单查找）
    if (menu.path && menu.path.startsWith('/')) {
      pathToMenuMap.set(menu.path, menuWithoutChildren)
    }
  })

  const tree: any[] = []

  // 构建树结构
  filteredMenus.forEach(menu => {
    const menuId = menu.ID || menu.id || menu.path
    const menuItem = menuMap.get(menuId)

    if (!menuItem) {
      return
    }

    // 判断父菜单ID - 支持系统菜单(parentId)和插件菜单(parentPath)
    let parentId = null

    if (menu.parentPath !== undefined) {
      // 插件菜单,使用 parentPath
      parentId = menu.parentPath || null
    } else if (menu.parentId !== undefined) {
      // 系统菜单,使用 parentId
      // 注意:系统菜单的 parentId 可能是 0 或数字
      parentId = menu.parentId === 0 ? null : menu.parentId
    }

    if (parentId && menuMap.has(parentId)) {
      // 有父菜单，添加到父菜单的 children（通过数字ID查找）
      const parent = menuMap.get(parentId)
      // 确保 children 数组存在
      if (!parent.children) {
        parent.children = []
      }
      parent.children.push(menuItem)
    } else if (parentId && pathToMenuMap.has(parentId)) {
      // 通过path查找父菜单（用于插件菜单）
      const parent = pathToMenuMap.get(parentId)
      if (!parent.children) {
        parent.children = []
      }
      parent.children.push(menuItem)
    } else if (parentId) {
      // parentId 存在但找不到父菜单,作为顶级菜单
      tree.push(menuItem)
    } else {
      // 没有父菜单，添加到根节点
      tree.push(menuItem)
    }
  })

  // 对每个层级的菜单按 sort 排序
  const sortMenus = (menus: any[]) => {
    menus.sort((a, b) => (a.sort || 0) - (b.sort || 0))
    menus.forEach(menu => {
      if (menu.children && menu.children.length > 0) {
        sortMenus(menu.children)
      }
    })
  }

  sortMenus(tree)

  // 清理空的children数组 - 关键修复！
  const cleanEmptyChildren = (nodes: any[]) => {
    for (let i = 0; i < nodes.length; i++) {
      const node = nodes[i]
      // 详细日志

      // 检查 children 是否存在且为空数组
      if (Array.isArray(node.children) && node.children.length === 0) {
        delete node.children
        // 关键修复：明确设置 hasChildren 为 false
        node.hasChildren = false
      } else if (Array.isArray(node.children) && node.children.length > 0) {
        // 关键修复：明确设置 hasChildren 为 true
        node.hasChildren = true
        cleanEmptyChildren(node.children)
      } else if (node.children) {
        // children 存在但不是数组，删除它
        delete node.children
        node.hasChildren = false
      } else {
        // 明确设置 hasChildren 为 false
        node.hasChildren = false
      }
    }
  }

  cleanEmptyChildren(tree)

  return tree
}

// 加载菜单
let menuRequest = 0
const loadMenu = async () => {
  const request = ++menuRequest
  const token = localStorage.getItem('token')
  try {
    // 从后端获取用户菜单（后端已根据用户权限过滤，包括插件菜单）
    const systemMenus = await getUserMenu() || []
    if (request !== menuRequest || token !== localStorage.getItem('token')) return

    // 展平菜单树
    const flattenMenus = (menus: any[], result: any[] = []) => {
      menus.forEach(menu => {
        // 移除children属性，避免旧的children数据干扰
        const { children, ...menuWithoutChildren } = menu
        result.push(menuWithoutChildren)
        if (children && children.length > 0) {
          flattenMenus(children, result)
        }
      })
      return result
    }

    const flatSystemMenus = flattenMenus(systemMenus)

    // 构建菜单树
    menuList.value = buildMenuTree(flatSystemMenus)
  } catch (error) {
    if (request !== menuRequest || token !== localStorage.getItem('token')) return
    menuList.value = []
    ElMessage.error('加载菜单失败')
  }
}

watch(() => permissions.navigationKey, () => { if (permissions.ready) void loadMenu() })

const handleUserCommand = (command: string) => {
  if (command === 'logout') {
    handleLogout()
  } else if (command === 'profile') {
    router.push('/profile')
  }
}

const handleLogout = () => {
  // 清除MFA缓存和标记
  import('@/router').then(({ clearMFAFlag }) => clearMFAFlag())
  userStore.logout()
  router.push('/login')
}

onUnmounted(() => {
  menuRequest++
  document.documentElement.classList.remove('viewport-workspace')
  window.removeEventListener('resize', syncSidebarWithViewport)
  window.removeEventListener('keydown', handleLayoutKeydown)
})

onMounted(async () => {
  window.addEventListener('resize', syncSidebarWithViewport)
  window.addEventListener('keydown', handleLayoutKeydown)

  // 加载系统配置
  if (!systemStore.loaded) {
    await systemStore.loadPublicConfig()
  }

  // 如果用户信息为空，先获取用户信息
  if (!userStore.userInfo) {
    try {
      await userStore.getProfile()
    } catch (error) {
    }
  }

  void loadMenu()
})
</script>

<style scoped>
.layout-container {
  height: 100vh;
}

.layout-container.is-viewport-workspace {
  height: 100dvh;
  overflow: hidden;
}

.is-viewport-workspace > .layout-content {
  min-width: 0;
  min-height: 0;
}

.el-main.is-viewport-workspace {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  padding: 0;
  overflow: hidden;
}

.el-aside {
  background-color: #000000 !important;
  color: #fff;
  box-shadow: 2px 0 6px rgba(0, 0, 0, 0.1);
  display: flex;
  flex-direction: column;
  height: 100vh;
  overflow: hidden;
  transition: width 0.2s ease;
  z-index: 2002;
}

.sidebar-scrim {
  position: fixed;
  inset: 0;
  z-index: 2001;
  padding: 0;
  border: 0;
  background: rgb(15 23 42 / 46%);
  cursor: default;
}

.logo {
  height: 80px;
  text-align: center;
  background: #000000;
  border-bottom: 1px solid rgba(255, 255, 255, 0.1);
  margin: 0;
  flex-shrink: 0;
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
}

.logo-image {
  max-height: 60px;
  max-width: 200px;
  object-fit: contain;
}

.logo-text {
  display: inline-flex;
  align-items: center;
  font-size: 32px;
  font-weight: 600;
  font-style: italic;
  line-height: 1;
}

.logo-ops {
  color: #ffffff;
}

.logo-hub {
  background-color: #FFAF35;
  color: #000000;
  padding: 4px 10px;
  border-radius: 6px;
  margin-left: 2px;
  line-height: 1;
}

.logo-compact {
  width: 42px;
  height: 42px;
  border-radius: 10px;
  background: #FFAF35;
  color: #000;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 18px;
  font-weight: 800;
  font-style: italic;
}

/* 用户信息区域 */
.user-section {
  padding: 0;
  flex-shrink: 0;
  width: 100%;
  min-width: 260px;
  max-width: 260px;
}

.user-info-wrapper {
  padding: 16px 20px;
  display: flex;
  align-items: center;
  gap: 12px;
  border-top: 1px solid rgba(255, 255, 255, 0.1);
  background: #000000;
  cursor: pointer;
  transition: all 0.3s ease;
  width: 100%;
  min-width: 260px;
  max-width: 260px;
  box-sizing: border-box;
}

.user-info-wrapper:hover {
  background-color: rgba(255, 175, 53, 0.1);
}

/* 确保 dropdown 也填满宽度 */
.user-section :deep(.el-dropdown) {
  width: 100%;
}

.el-aside.is-collapsed .user-section,
.el-aside.is-collapsed .user-info-wrapper {
  min-width: 72px;
  max-width: 72px;
}

.el-aside.is-collapsed .user-info-wrapper {
  justify-content: center;
  padding: 14px 10px;
}

.el-aside.is-collapsed .user-details,
.el-aside.is-collapsed .dropdown-icon {
  display: none;
}

.el-aside.is-collapsed :deep(.el-menu-item),
.el-aside.is-collapsed :deep(.el-sub-menu__title) {
  margin-left: 8px;
  margin-right: 8px;
  padding: 0 16px !important;
  justify-content: center;
}

.el-aside.is-collapsed :deep(.el-menu-item .el-icon),
.el-aside.is-collapsed :deep(.el-sub-menu__title .el-icon) {
  margin-right: 0 !important;
}

.user-avatar :deep(.el-avatar) {
  background-color: #FFAF35;
  border: 2px solid rgba(255, 255, 255, 0.2);
}

.user-avatar :deep(.el-icon) {
  font-size: 20px;
  color: #fff;
}

.user-details {
  flex: 1;
  min-width: 0;
}

.user-name {
  color: #fff;
  font-size: 14px;
  font-weight: 500;
  margin-bottom: 2px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.user-role {
  color: hsla(0, 0%, 100%, 0.55);
  font-size: 12px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.dropdown-icon {
  color: hsla(0, 0%, 100%, 0.55);
  font-size: 14px;
  transition: transform 0.3s;
}

:deep(.el-dropdown:hover .dropdown-icon) {
  transform: rotate(180deg);
}

/* 下拉菜单样式 */
:deep(.el-dropdown-menu) {
  background-color: #ffffff !important;
  border: 1px solid #e4e7ed;
  padding: 4px 0;
}

:deep(.el-dropdown-menu__item) {
  color: #606266 !important;
  line-height: 40px;
  padding: 0 16px;
}

:deep(.el-dropdown-menu__item:hover) {
  background-color: #ecf5ff !important;
  color: #409eff !important;
}

:deep(.el-dropdown-menu__item.is-divided) {
  border-top: 1px solid #e4e7ed;
  margin-top: 4px;
  padding-top: 8px;
}

:deep(.el-dropdown-menu__item .el-icon) {
  color: #606266 !important;
  margin-right: 8px;
  font-size: 16px;
}

:deep(.el-dropdown-menu__item:hover .el-icon) {
  color: #409eff !important;
}

.el-menu {
  border-right: none !important;
  background-color: #000000 !important;
  flex: 1 1 auto;
  overflow-y: auto; /* 允许垂直滚动 */
  overflow-x: hidden; /* 隐藏水平滚动 */
}

/* 自定义滚动条样式 */
.el-menu::-webkit-scrollbar {
  width: 6px;
}

.el-menu::-webkit-scrollbar-track {
  background: transparent;
}

.el-menu::-webkit-scrollbar-thumb {
  background-color: rgba(255, 255, 255, 0.2);
  border-radius: 3px;
  transition: background-color 0.3s;
}

.el-menu::-webkit-scrollbar-thumb:hover {
  background-color: rgba(255, 255, 255, 0.3);
}

/* 覆盖 Element Plus 菜单样式 */
:deep(.el-menu) {
  background-color: #000000 !important;
}

:deep(.el-menu-item) {
  color: #fff !important;
  background-color: transparent !important;
  font-size: 16px !important;
  padding-left: 20px !important; /* 从24px改为20px,往左移 */
  height: 48px !important;
  line-height: 48px !important;
  transition: background-color 0.3s ease, color 0.3s ease;
  margin: 4px 12px; /* 上下4px间距,左右12px */
  border-radius: 8px; /* 圆角效果 */
}

:deep(.el-menu-item:hover) {
  background-color: transparent !important;
  color: #d4af37 !important;
}

:deep(.el-menu-item.is-active) {
  background-color: #d4af37 !important;
  color: #000000 !important;
  border-radius: 8px; /* 圆角效果 */
}

:deep(.el-menu-item .el-icon) {
  color: inherit;
  font-size: 18px !important;
  margin-right: 12px !important;
  transition: color 0.3s ease;
}

/* 子菜单标题样式 */
:deep(.el-sub-menu__title) {
  color: #fff !important;
  background-color: transparent !important;
  font-size: 16px !important;
  padding-left: 20px !important; /* 从24px改为20px,往左移 */
  height: 48px !important;
  line-height: 48px !important;
  transition: background-color 0.3s ease, color 0.3s ease;
  margin: 4px 12px; /* 上下4px间距,左右12px */
  border-radius: 8px; /* 圆角效果 */
  position: relative;
}

:deep(.el-sub-menu__title:hover) {
  background-color: transparent !important;
  color: #d4af37 !important;
}

:deep(.el-sub-menu.is-active > .el-sub-menu__title) {
  background-color: transparent !important;
  color: #d4af37 !important;
  border-radius: 8px; /* 圆角效果 */
}

:deep(.el-sub-menu.is-active > .el-sub-menu__title::before) {
  position: absolute;
  top: 50%;
  left: 0;
  width: 2px;
  height: 22px;
  border-radius: 999px;
  background: #d4af37;
  content: '';
  transform: translateY(-50%);
}

:deep(.el-sub-menu__title .el-icon) {
  color: inherit;
  font-size: 18px !important;
  margin-right: 12px !important;
  transition: color 0.3s ease;
}

/* 子菜单项样式 - 内联菜单的子项 */
:deep(.el-menu--inline .el-menu-item) {
  padding-left: 48px !important; /* 从56px改为48px,与父菜单的间距保持一致 */
  margin: 4px 20px; /* 上下4px间距,左右20px(更大,使背景更小) */
  border-radius: 6px; /* 子菜单圆角稍小 */
}

/* 禁用子菜单展开动画，防止抖动 */
:deep(.el-menu--collapse-transition) {
  transition: none !important;
}

:deep(.el-menu--inline) {
  transition: none !important;
}

:deep(.el-sub-menu__title) {
  transition: background-color 0.3s ease, color 0.3s ease !important;
}

/* 子菜单展开时不使用动画 */
:deep(.el-menu--vertical .el-sub-menu .el-menu) {
  transition: none !important;
}

/* 彻底禁用 el-menu 的折叠转换动画 */
:deep(.el-menu.el-menu--vertical) {
  --el-transition-duration: 0s;
}

:deep(.el-menu--vertical .el-menu--popup) {
  animation: none !important;
}

/* 禁用子菜单折叠器的过渡动画 */
:deep(.el-menu--vertical .el-sub-menu .el-sub-menu__title .el-sub-menu__icon-arrow) {
  transition: none !important;
}

:deep(.el-menu--vertical > .el-sub-menu.is-opened > .el-sub-menu__title .el-sub-menu__icon-arrow) {
  transform: none !important;
}

/* 子菜单项选中状态 */
:deep(.el-menu--inline .el-menu-item.is-active) {
  background-color: #d4af37 !important;
  color: #000000 !important;
  border-radius: 6px; /* 圆角效果 */
}

/* 禁用菜单样式 */
:deep(.menu-disabled) {
  opacity: 0.4 !important;
  cursor: not-allowed !important;
}

:deep(.menu-disabled.el-menu-item) {
  pointer-events: none !important;
}

:deep(.menu-disabled.el-sub-menu__title) {
  pointer-events: none !important;
}

:deep(.menu-disabled .el-icon) {
  opacity: 0.5 !important;
}

:deep(.menu-disabled span) {
  opacity: 0.7 !important;
}

.el-header {
  background-color: #fff;
  border-bottom: 1px solid #e6e6e6;
  display: flex;
  align-items: center;
  padding: 0 20px;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.08);
}

.header-content {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 20px;
}

.sidebar-toggle {
  flex: 0 0 auto;
  color: #606266;
  font-size: 18px;
}

.sidebar-toggle:hover {
  color: #b88230;
  background: #fff8e6;
}

.header-logo {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  height: 64px;
}

.header-image {
  max-height: 50px;
  max-width: 400px;
  width: auto;
  height: auto;
  object-fit: contain;
}

.breadcrumb {
  flex: 1;
  display: flex;
  align-items: center;
}

.aiops-header-capsule {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 32px;
  padding: 0 13px;
  border-radius: 999px;
  border: 1px solid #ebd594;
  background: linear-gradient(180deg, #fffcf2 0%, #fbf3da 100%);
  color: #6d4c07;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.18s ease;
  white-space: nowrap;
}

.aiops-header-capsule:hover {
  background: #111827;
  border-color: #111827;
  color: #fde68a;
  box-shadow: 0 2px 8px rgba(15, 23, 42, 0.14);
}

.aiops-header-capsule .capsule-icon {
  font-size: 14px;
}

.el-main {
  --layout-content-padding: 20px;
  --layout-content-background: #f0f2f5;
  background-color: var(--layout-content-background);
  padding: var(--layout-content-padding);
}

@media (max-width: 1600px) {
  .el-main {
    --layout-content-padding: 12px;
  }

  .el-header {
    padding: 0 12px;
  }
}

@media (max-width: 767px) {
  .el-aside.is-mobile {
    position: fixed;
    inset: 0 auto 0 0;
    width: min(82vw, 300px) !important;
    max-width: 300px;
    box-shadow: 8px 0 28px rgb(15 23 42 / 28%);
  }

  .el-aside.is-mobile .user-section,
  .el-aside.is-mobile .user-info-wrapper {
    width: 100%;
    min-width: 0;
    max-width: none;
  }

  .el-header {
    padding: 0 10px;
  }

  .header-content {
    gap: 10px;
    padding-right: 48px;
  }

  .breadcrumb {
    min-width: 0;
    overflow: hidden;
  }

  .header-logo {
    height: 56px;
  }

  .header-image {
    max-width: 132px;
    max-height: 38px;
  }
}

.el-main.is-wallboard-workspace {
  padding: 0 !important;
  background-color: #070e1b !important;
  overflow-x: hidden;
}

</style>
