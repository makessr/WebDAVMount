// Local UI fixture only. Synthetic responses, no client configuration or secrets.
import {createServer} from '../frontend/node_modules/vite/dist/node/index.js'
import vue from '../frontend/node_modules/@vitejs/plugin-vue/dist/index.mjs'
import {fileURLToPath} from 'node:url'
const root=fileURLToPath(new URL('../frontend/',import.meta.url))
const mock=String.raw`
let profiles=[{id:'qa-one',name:'测试网盘一',drive:'W:',url:'https://one.example.com/',user:'qa'},{id:'qa-two',name:'测试网盘二',drive:'X:',url:'https://two.example.com/',user:'qa'}]
const rows=[{index:0,name:'迁移网盘',url:'https://migrate.example.com/dav/',user:'qa',drive:'D:',originalDrive:'W:',status:'ready',message:'名称或盘符已调整，请核对'},{index:1,name:'测试网盘一',url:'https://one.example.com/',user:'qa',drive:'',originalDrive:'W:',status:'duplicate',message:'相同地址和用户名已存在，保留原连接'}]
window.__transferCalls=[]
export const Call={ByName:async(full,...args)=>{
 const name=full.split('.').at(-1);window.__transferCalls.push({name,argumentCount:args.length})
 if(name==='Snapshot')return {version:'0.26.0 UI测试',profiles:structuredClone(profiles),mounts:[],engineOnline:true}
 if(name==='LoginStartupInfo')return {available:true,enabled:false,executable:'隔离界面测试'}
 if(name==='AutoRecoveryInfo')return {enabled:false,active:false,state:'disabled',message:'已关闭'}
 if(name==='MaintenanceInfo')return {settings:{remoteChecks:false,engineWatchdog:false},connections:{}}
 if(name==='ExportConnectionBackup')return {path:'F:\\测试备份\\网盘连接.wdmconnections',count:args[0].length,includesPasswords:args[2]}
 if(name==='PreviewConnectionImport')return {token:'synthetic-preview',createdAt:new Date().toISOString(),expiresAt:new Date(Date.now()+600000).toISOString(),includesPasswords:false,rows}
 if(name==='ApplyConnectionImport'){if(args[0]!=='synthetic-preview'||args[1].join(',')!=='0')throw Error('unexpected selection');profiles.push({id:'qa-import',name:rows[0].name,url:rows[0].url,user:'qa',drive:'D:',autoMount:false});return 1}
 if(name==='DiscardConnectionImport')return null
 throw Error('Unexpected fixture API: '+name)
}}
`
const server=await createServer({root,configFile:false,plugins:[{name:'synthetic-runtime',enforce:'pre',resolveId(id){if(id==='@wailsio/runtime')return '\0fixture-runtime'},load(id){if(id==='\0fixture-runtime')return mock}},vue()],server:{host:'127.0.0.1',port:0}})
await server.listen();process.stdout.write(JSON.stringify({url:server.resolvedUrls.local[0]})+'\n')
for(const signal of ['SIGINT','SIGTERM'])process.on(signal,async()=>{await server.close();process.exit(0)})
