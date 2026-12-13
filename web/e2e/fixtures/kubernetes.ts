export const mockUser = {
  id: 1,
  username: 'e2e-viewer',
  realName: '只读验收用户',
  avatar: '',
  roles: [{ id: 1, code: 'viewer', name: '只读用户' }],
}

export const mockMenus = [
  {
    ID: 100,
    name: '容器管理',
    path: '/kubernetes',
    parentId: 0,
    icon: 'Platform',
    sort: 100,
    status: 1,
    visible: 1,
    children: [
      {
        ID: 101,
        name: '节点管理',
        path: '/kubernetes/nodes',
        parentId: 100,
        icon: 'Monitor',
        sort: 2,
        status: 1,
        visible: 1,
      },
    ],
  },
]

export const mockCluster = {
  id: 4,
  name: 'kind-workbench-e2e',
  alias: 'kind-e2e',
  status: 1,
  version: 'v1.35.0',
}
