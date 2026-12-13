import request from '@/utils/request'

export interface AvailabilityBucket { start: string; end: string; status: string; responseTime: number | null }
export interface AvailabilityStats { uptime: number | null; onlineSeconds: number; offlineSeconds: number; observedSeconds: number; averageResponse: number | null; alerts: number }
export type AvailabilityType = 'http' | 'http_keyword' | 'http_json' | 'ping' | 'tcp' | 'dns' | 'push' | 'websocket' | 'mysql' | 'postgres' | 'redis' | 'kafka' | 'kafka_lag' | 'rabbitmq' | 'rabbitmq_queue' | 'ntp' | 'sftp' | 'smtp' | 'mqtt' | 'snmp' | 'docker' | 'sqlserver' | 'mongodb' | 'oracle' | 'grpc' | 'kafka_producer' | 'group' | 'manual' | 'system_service' | 'pm2' | 'browser'
export interface AvailabilityProbeOptions { keyword: string; invertKeyword: boolean; jsonPointer: string; operator: string; expected: string; dnsRecord: string; dnsResolver: string; dnsExpected: string; database: string; tlsEnabled: boolean; topic: string; consumerGroup: string; vhost: string; queue: string; maxLag: number;
 retryInterval?: number; invert?: boolean; maxRedirects?: number; proxyUrl?: string; proxyCredentialId?: number;
 oauthUrl?: string; oauthScope?: string; oauthAudience?: string; conditions?: {pointer:string;operator:string;expected:string}[];conditionMode?: string;
 ntpMaxOffset?: number;ntpMaxStratum?: number;ntpMaxDispersion?:number;sftpPath?: string;sshHostKey?: string;smtpMode?: string;mqttMode?: string;
 snmpVersion?: string;snmpOid?: string;snmpLevel?: string;snmpAuth?: string;snmpPrivacy?: string;snmpContext?: string;compare?: boolean;
 rabbitMode?: string;rabbitNodes?: string[];sqlQuery?: string;mongoCommand?: string;grpcService?: string;grpcMethod?: string;grpcProto?: string;
 browserSelector?: string;memberIds?: number[];manualStatus?: string;manualReason?: string;
}
export interface AvailabilitySchedule { enabled: boolean; timezone: string; weekdays: number[]; start: string; durationMinutes: number }
export interface AvailabilityNode { id?: number; hostId: number; name: string; location: string; enabled: boolean; online?: boolean; agentVersion?: string; osType?:string; canEdit?: boolean }
export interface AvailabilityPage { id?: number; slug: string; title: string; published: boolean; description?:string;logoUrl?:string;domains?:string[];announcements?:{id?:string;title:string;content:string;status:string;createdAt?:string;resolvedAt?:string|null}[]; entries: { monitorId: number; name: string;group?:string }[] }
export const availabilityTypes: {value: AvailabilityType; label: string}[] = [ {value:'http',label:'HTTP / HTTPS'},{value:'http_keyword',label:'HTTP 关键词'},{value:'http_json',label:'HTTP JSON'},{value:'ping',label:'Ping'},{value:'tcp',label:'TCP'},{value:'dns',label:'DNS'},{value:'push',label:'主动心跳'},{value:'websocket',label:'WebSocket'},{value:'mysql',label:'MySQL'},{value:'postgres',label:'PostgreSQL'},{value:'redis',label:'Redis'},{value:'kafka',label:'Kafka'},{value:'rabbitmq',label:'RabbitMQ'},{value:'kafka_lag',label:'Kafka 消费积压'},{value:'rabbitmq_queue',label:'RabbitMQ 队列积压'},
{value:'ntp',label:'NTP 时间服务'},{value:'sftp',label:'SFTP'},{value:'smtp',label:'SMTP 邮件服务'},{value:'mqtt',label:'MQTT'},{value:'snmp',label:'SNMP'},
{value:'docker',label:'Docker 容器'},{value:'sqlserver',label:'SQL Server'},{value:'mongodb',label:'MongoDB'},{value:'oracle',label:'Oracle'},{value:'grpc',label:'gRPC'},
{value:'kafka_producer',label:'Kafka 生产验证'},{value:'group',label:'服务聚合'},{value:'manual',label:'手动状态'},{value:'system_service',label:'系统服务'},{value:'pm2',label:'PM2 进程'},{value:'browser',label:'浏览器页面'} ]
export const availabilityTypeGroups=[
 {label:'网络与网站',types:['http','http_keyword','http_json','browser','ping','tcp','dns','ntp','sftp','smtp','websocket','grpc']},
 {label:'数据库',types:['mysql','postgres','sqlserver','mongodb','oracle','redis']},
 {label:'消息中间件',types:['kafka','kafka_lag','kafka_producer','rabbitmq','rabbitmq_queue','mqtt']},
 {label:'主机与设备',types:['docker','system_service','pm2','snmp']},
 {label:'状态与汇总',types:['push','group','manual']}
].map(g=>({...g,types:availabilityTypes.filter(t=>g.types.includes(t.value))}))
export const availabilityAgentOnly=(t:string)=>['docker','system_service','pm2'].includes(t)
export const availabilityPassive=(t:string)=>['push','group','manual'].includes(t)
export const availabilityHasRequest = (t: string) => ['http','http_keyword','http_json','websocket','rabbitmq','rabbitmq_queue','grpc','kafka_producer','browser'].includes(t)
export const newAvailabilityOptions = (): AvailabilityProbeOptions => ({keyword:'',invertKeyword:false,jsonPointer:'/status',operator:'eq',expected:'ok',dnsRecord:'A',dnsResolver:'',dnsExpected:'',database:'',tlsEnabled:false,topic:'',consumerGroup:'',vhost:'/',queue:'',maxLag:1000,retryInterval:0,invert:false,maxRedirects:10,proxyUrl:'',proxyCredentialId:0,oauthUrl:'',oauthScope:'',oauthAudience:'',conditions:[],conditionMode:'all',ntpMaxOffset:1000,ntpMaxStratum:16,ntpMaxDispersion:500,sftpPath:'',sshHostKey:'',smtpMode:'starttls',mqttMode:'connect',snmpVersion:'2c',snmpOid:'.1.3.6.1.2.1.1.3.0',snmpLevel:'authPriv',snmpAuth:'SHA',snmpPrivacy:'AES',snmpContext:'',compare:false,rabbitMode:'overview',rabbitNodes:[],sqlQuery:'',mongoCommand:'',grpcService:'',grpcMethod:'',grpcProto:'',browserSelector:'',memberIds:[],manualStatus:'normal',manualReason:''})
export const newAvailabilitySchedule = (): AvailabilitySchedule => ({enabled:false,timezone:'Asia/Shanghai',weekdays:[0,1,2,3,4,5,6],start:'02:00',durationMinutes:60})
export interface AvailabilityConfig {
  id?: number; name: string; type: AvailabilityType; options: AvailabilityProbeOptions; probeNodeId: number; dependencies: number[]; maintenanceSchedule: AvailabilitySchedule; target: string; groupId: number; hostId: number; tags: string
  enabled: boolean; interval: number; timeout: number; failureThreshold: number; recoveryThreshold: number; repeatInterval: number
  notify: boolean; notifyRecovery: boolean; channelIds: number[]; method: string; acceptedCodes: string; verifyTLS: boolean
  sslWarningDays: number; responseThreshold: number; credentialId: number; revision: number
  maintenanceStart: string | null; maintenanceEnd: string | null; request?: { headers: Record<string, string>; body: string }
}
export interface AvailabilityMonitor extends AvailabilityConfig {
  id: number; status: string; responseTime: number | null; statusCode: number; message: string; sslExpiry: string | null
  lastCheck: string | null; nextCheck: string | null; enabledAt: string | null; createdAt: string
  requestConfigured: boolean; pushTokenConfigured: boolean; pushLastAt: string | null; location: string; observed: string; suppressedBy: string[]; value: number | null; canEdit: boolean; bars: AvailabilityBucket[]; stats: AvailabilityStats
}
export interface AvailabilityIncident { id: number; status: string; reason: string; startedAt: string; confirmedAt: string; recoveredAt: string | null; closedAt: string | null; closeReason: string; durationSeconds: number }
export interface AvailabilityEvent { id: number; action: string; summary: string; occurredAt: string; revision: number }
export interface AvailabilityCheck { id: number; status: string; responseTime: number | null; statusCode: number; message: string; checkedAt: string; location: string; value: number | null }
export interface AvailabilityDetail { monitor: AvailabilityMonitor; start: string; end: string; stats: AvailabilityStats; trend: AvailabilityBucket[]; incidents: AvailabilityIncident[]; incidentTotal: number; events: AvailabilityEvent[]; checks: AvailabilityCheck[]; checkTotal: number }
export interface AvailabilityGroup { id: number; name: string }
export interface AvailabilityImportEntry { sourceKey: string; groupName: string; config: AvailabilityConfig }
const base = '/api/v1/plugins/monitor/availability'
export const listAvailability = () => request.get<{ list: AvailabilityMonitor[]; total: number }>(base)
export const getAvailability = (id: number, window = '24h', page = 1) => request.get<AvailabilityDetail>(`${base}/${id}`, { params: { window, page } })
export const saveAvailability = (data: AvailabilityConfig) => data.id ? request.put(`${base}/${data.id}`, data) : request.post(base, data)
export const deleteAvailability = (id: number) => request.delete(`${base}/${id}`)
export const checkAvailability = (id: number) => request.post(`${base}/${id}/check`)
export const batchAvailability = (data: { ids: number[]; enabled?: boolean; maintenanceStart?: string; maintenanceEnd?: string; clearMaintenance?: boolean }) => request.post(`${base}/batch`, data)
export const getAvailabilityGroups = () => request.get<AvailabilityGroup[]>(`${base}/groups`)
export const createAvailabilityGroup = (name: string) => request.post(`${base}/groups`, { name })
export const deleteAvailabilityGroup = (id: number) => request.delete(`${base}/groups/${id}`)
export const getAvailabilityOptions = () => request.get<{ channels: { id: number; name: string; channelType: string }[]; credentials: { id: number; name: string; authMethod: string; category: string; targetType: string }[]; admin: boolean }>(`${base}/options`)
export const importAvailability = (items: AvailabilityImportEntry[], dryRun: boolean) => request.post<{ preview?: { name: string; type: string; target: string; groupName: string; exists: boolean; enabled: boolean }[]; created?: number; skipped?: number }>(`${base}/import`, { items, dryRun })

export function newAvailabilityConfig(): AvailabilityConfig {
  return { options: newAvailabilityOptions(), probeNodeId: 0, dependencies: [], maintenanceSchedule: newAvailabilitySchedule(), name: '', type: 'http', target: '', groupId: 0, hostId: 0, tags: '', enabled: true, interval: 60, timeout: 10, failureThreshold: 3, recoveryThreshold: 2, repeatInterval: 600, notify: false, notifyRecovery: true, channelIds: [], method: 'GET', acceptedCodes: '200-399', verifyTLS: true, sslWarningDays: 30, responseThreshold: 0, credentialId: 0, revision: 0, maintenanceStart: null, maintenanceEnd: null }
}

// Kuma versions/export tools use either a monitor array or an id-keyed object.
// Only supported, explicit configuration fields are carried across.
export function parseKumaExport(raw: string): { items: AvailabilityImportEntry[]; skipped: string[] } {
  const data = JSON.parse(raw)
  if (data.format === 'opshub-availability-v2' && Array.isArray(data.items)) return {items:data.items,skipped:[]}
  const source = data.monitorList ?? data.monitors ?? data.monitor_list ?? data
  const rows: any[] = Array.isArray(source) ? source : Object.values(source)
  if (!rows.length || !rows.every(r => r && typeof r === 'object' && typeof r.type === 'string')) throw new Error('请选择包含 monitors 或 monitorList 的 Kuma 配置文件')
  const groups = new Map(rows.filter(r => r.type === 'group').map(r => [String(r.id), r.name]))
  const items: AvailabilityImportEntry[] = [], skipped: string[] = []
  const aliases:Record<string,string>={port:'tcp',keyword:'http_keyword','json-query':'http_json','websocket-upgrade':'websocket','real-browser':'browser','kafka-producer':'kafka_producer','system-service':'system_service',oracledb:'oracle'}
  const ports:Record<string,number>={mysql:3306,postgres:5432,redis:6379,sqlserver:1433,mongodb:27017,oracle:1521,sftp:22,smtp:587,mqtt:1883,snmp:161,ntp:123,grpc:50051,kafka_producer:9092}
  for(const row of rows){
    if(row.type==='group')continue
    const type=(aliases[row.type]||row.type) as AvailabilityType
    if(!availabilityTypes.some(t=>t.value===type)){skipped.push(`${row.name||row.id}：未支持的类型 ${row.type}`);continue}
    if(type==='group'){skipped.push(`${row.name}：聚合成员需要在目标环境重新选择`);continue}
    const config=newAvailabilityConfig(),o=config.options
    Object.assign(config,{name:row.name||row.hostname||row.url,type,enabled:row.active!==false&&row.active!==0,interval:Number(row.interval||60),timeout:Number(row.timeout||10),failureThreshold:Number(row.maxretries||0)+1,recoveryThreshold:1,repeatInterval:Number(row.resendInterval||0)*Number(row.interval||60),verifyTLS:!row.ignoreTls,method:row.method||'GET'})
    o.retryInterval=Number(row.retryInterval||0);o.invert=Boolean(row.upsideDown);o.maxRedirects=Number(row.maxredirects??10)
    o.keyword=String(row.keyword||row.mqttSuccessMessage||'');o.invertKeyword=Boolean(row.invertKeyword)
    o.database=String(row.database||'');o.topic=String(row.mqttTopic||row.kafkaProducerTopic||'');o.tlsEnabled=Boolean(row.kafkaProducerSsl||row.grpcEnableTls)
    o.sftpPath=String(row.sftpPath||'');o.smtpMode=String(row.smtpSecurity||'starttls');o.mqttMode=row.mqttTopic?'message':'connect'
    o.snmpVersion=String(row.snmpVersion||'2c');o.snmpOid=String(row.snmpOid||o.snmpOid)
    o.ntpMaxOffset=Number(row.ntpTimeOffsetThreshold||1000);o.ntpMaxStratum=Number(row.ntpStratumThreshold||16);o.ntpMaxDispersion=Number(row.ntpRootDispersionThreshold||500)
    o.sqlQuery=String(row.databaseQuery||'');o.grpcService=String(row.grpcServiceName||'');o.grpcMethod=String(row.grpcMethod||'');o.grpcProto=String(row.grpcProtobuf||'')
    if(type==='mongodb'){o.mongoCommand=o.sqlQuery;o.sqlQuery=''}
    if(row.proxyId){config.enabled=false;skipped.push(`${config.name}：代理需重新绑定后启用`)}
    if(type==='mqtt'&&row.mqttCheckType&&row.mqttCheckType!=='keyword'){skipped.push(`${config.name}：MQTT 复杂条件需重新配置，未导入`);continue}
    o.manualStatus=Number(row.manual_status||0)===1?'normal':'abnormal'
    let hostname=String(row.hostname||''),port=Number(row.port||ports[type]||0),needsCredential=false
    if(row.databaseConnectionString){try{const u=new URL(row.databaseConnectionString);hostname=u.hostname.replace(/^\[|\]$/g,'');port=Number(u.port||ports[type]);o.database=decodeURIComponent(u.pathname.replace(/^\//,''));o.tlsEnabled=u.searchParams.get('sslmode')!=='disable'&&['require','verify-full'].includes(u.searchParams.get('sslmode')||'');needsCredential=Boolean(u.username||u.password)}catch{skipped.push(`${config.name}：数据库连接串需改为主机和端口，未导入`);continue}}
    if(type==='kafka_producer'){try{const brokers=typeof row.kafkaProducerBrokers==='string'?JSON.parse(row.kafkaProducerBrokers):row.kafkaProducerBrokers;if(Array.isArray(brokers)&&brokers.length===1){const raw=String(brokers[0]);hostname=raw.substring(0,raw.lastIndexOf(':'));port=Number(raw.substring(raw.lastIndexOf(':')+1))}else{skipped.push(`${config.name}：多个 Kafka Broker 需重新配置，未导入`);continue}}catch{skipped.push(`${config.name}：Kafka Broker 格式无效，未导入`);continue}}
    config.target=['http','http_keyword','http_json','browser','websocket'].includes(type)?String(row.url||''):['ping','dns'].includes(type)?hostname:type==='push'?config.name:availabilityAgentOnly(type)?String(row.docker_container||row.systemServiceName||row.pm2ProcessName||config.name):type==='manual'?config.name:`${hostname.includes(':')?'['+hostname+']':hostname}:${port}`
    if(type==='grpc')config.target=String(row.grpcUrl||config.target).replace(/^https?:\/\//,'').replace(/\/$/,'')
    if(type==='rabbitmq'){try{const nodes=typeof row.rabbitmqNodes==='string'?JSON.parse(row.rabbitmqNodes):row.rabbitmqNodes;if(!Array.isArray(nodes)||!nodes.length)throw new Error();config.target=String(nodes[0]);o.rabbitNodes=nodes.slice(1).map(String);o.rabbitMode='health'}catch{skipped.push(`${config.name}：RabbitMQ 节点地址无效，未导入`);continue}}
    if(type==='http_json'){const path=String(row.jsonPath||'');if(path.startsWith('/'))o.jsonPointer=path;else if(/^\$?(\.[A-Za-z_][A-Za-z0-9_]*)*$/.test(path))o.jsonPointer=path.replace(/^\$/,'').replace(/\./g,'/');else{skipped.push(`${config.name}：JSON 表达式需转换为字段条件，未导入`);continue};o.expected=String(row.expectedValue??'');o.operator=({'==':'eq','===':'eq','!=':'ne','!==':'ne','>':'gt','>=':'gte','<':'lt','<=':'lte'} as Record<string,string>)[row.jsonPathOperator]||'eq'}
    if(row.conditions&&row.conditions!=='null'){let conditions:any;try{conditions=typeof row.conditions==='string'?JSON.parse(row.conditions):row.conditions}catch{conditions={children:[{}]}};if(conditions?.children?.length){skipped.push(`${config.name}：高级条件需重新确认，未导入`);continue}}
    const codes=row.accepted_statuscodes??row.accepted_status_codes;if(codes)config.acceptedCodes=Array.isArray(codes)?codes.join(','):typeof codes==='string'&&codes.startsWith('[')?JSON.parse(codes).join(','):codes
    if(availabilityHasRequest(type)){
      let headers:Record<string,string>={};try{headers=typeof row.headers==='string'?JSON.parse(row.headers||'{}'):(row.headers||{})}catch{skipped.push(`${config.name}：请求头格式无效，未导入`);continue}
      for(const key of Object.keys(headers)){if(/^(authorization|proxy-authorization|cookie|x-api-key)$/i.test(key)){delete headers[key];needsCredential=true}}
      config.request={headers,body:String(type==='grpc'?row.grpcBody||'':type==='kafka_producer'?row.kafkaProducerMessage||'':row.body||'')}
    }
    needsCredential=needsCredential||Boolean(row.authMethod&&row.authMethod!=='none')||['sftp','snmp'].includes(type)||Boolean(row.mqttUsername||row.rabbitmqUsername||row.sshUsername||row.kafkaProducerSaslOptions?.username)
    if(needsCredential||availabilityAgentOnly(type)){config.enabled=false;skipped.push(`${config.name}：将暂停导入，请绑定${availabilityAgentOnly(type)?'执行节点':'认证凭据'}`)}
    // Import is a draft: required credentials and local execution are bound later.
    items.push({sourceKey:`kuma:${row.id||type+':'+config.target}`,groupName:String(groups.get(String(row.parent))||''),config})
  }
  if(!items.length)throw new Error('文件中没有可导入的受支持监控')
  return { items, skipped }
}

export const listAvailabilityNodes = () => request.get<AvailabilityNode[]>(`${base}/nodes`)
export const saveAvailabilityNode = (data: AvailabilityNode) => data.id ? request.put(`${base}/nodes/${data.id}`,data) : request.post(`${base}/nodes`,data)
export const deleteAvailabilityNode = (id: number) => request.delete(`${base}/nodes/${id}`)
export const listAvailabilityPages = () => request.get<AvailabilityPage[]>(`${base}/status-pages`)
export const saveAvailabilityPage = (data: AvailabilityPage) => data.id ? request.put(`${base}/status-pages/${data.id}`,data) : request.post(`${base}/status-pages`,data)
export const deleteAvailabilityPage = (id: number) => request.delete(`${base}/status-pages/${id}`)
export const getAvailabilityRetention = () => request.get<{rawDays:number;rollupDays:number}>(`${base}/retention`)
export const saveAvailabilityRetention = (data: {rawDays:number;rollupDays:number}) => request.put(`${base}/retention`,data)
export const rotateAvailabilityPushToken = (id: number) => request.post<{token:string;endpoint:string}>(`${base}/${id}/push-token`)
export const exportAvailability = () => request.get<{format:string;items:AvailabilityImportEntry[]}>(`${base}/export`)

export const cloneAvailability=(id:number)=>request.post<{id:number}>(`${base}/${id}/clone`)
export const rotateAvailabilityMetricsToken=()=>request.post<{token:string;endpoint:string;expiresAt:string}>(`${base}/metrics-token`)
