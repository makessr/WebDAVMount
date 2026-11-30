// Synthetic Wails responses for visual/interaction checks only. No files move.
import {createServer} from '../frontend/node_modules/vite/dist/node/index.js'
import vue from '../frontend/node_modules/@vitejs/plugin-vue/dist/index.mjs'
import {fileURLToPath} from 'node:url'
const root=fileURLToPath(new URL('../frontend/',import.meta.url))
const mock=String.raw`
let pending={available:true,source:'C:\\界面测试\\WebDAVMount\\cache',target:'F:\\界面测试\\WebDAVMount-cache-demo',stage:'F:\\界面测试\\.WebDAVMount-migration-demo',files:20,bytes:1024*1024*1024}
let status={},timer,rejectMigration
export const Call={ByName:async(full,...args)=>{
 const name=full.split('.').at(-1)
 if(name==='Snapshot')return {version:'0.28.0 UI测试',profiles:[],mounts:[],engineOnline:true}
 if(name==='LoginStartupInfo')return {available:true,enabled:false}
 if(name==='AutoRecoveryInfo')return {enabled:false,active:false,state:'disabled'}
 if(name==='MaintenanceInfo')return {settings:{remoteChecks:false,engineWatchdog:false},connections:{}}
 if(name==='CacheInfo')return {settings:{baseDir:'',maxGiB:2},directory:pending.source||'F:\\界面测试\\WebDAVMount-cache-demo',logicalBytes:1024**3,allocatedBytes:512*1024**2,files:20}
 if(name==='CacheHistory')return {entries:[]}
 if(name==='PendingCacheMigration')return structuredClone(pending)
 if(name==='CacheMigrationStatus')return structuredClone(status)
 if(name==='DiscardCacheMigration'){pending={available:false};status={phase:'discarded',message:'迁移任务已放弃，原缓存和迁移副本均保留'};return null}
 if(name==='CancelOperation'){clearInterval(timer);status={...status,active:false,phase:'cancelled',message:'缓存迁移已暂停，原位置继续使用；可稍后继续迁移'};rejectMigration?.(Error('操作已取消'));return null}
 if(name==='ResumeCacheMigration'){
  status={active:true,phase:'copying',message:'正在复制现有缓存',files:8,totalFiles:20,bytes:400*1024**2,totalBytes:1024**3,reusedFiles:8,reusedBytes:400*1024**2,source:pending.source,retainedDirectory:pending.stage}
  return new Promise((resolve,reject)=>{rejectMigration=reject;timer=setInterval(()=>{
   status.files++;status.bytes=Math.min(status.totalBytes,status.bytes+52*1024**2)
   if(status.files===20){clearInterval(timer);status={...status,active:false,phase:'done',message:'缓存已迁移并校验，原缓存仍保留',retainedDirectory:''};pending={available:false};resolve(structuredClone(status))}
  },700)})
 }
 throw Error('Unexpected fixture API: '+name)
}}
`
const server=await createServer({root,configFile:false,plugins:[{name:'synthetic-cache-runtime',enforce:'pre',resolveId(id){if(id==='@wailsio/runtime')return '\0cache-fixture-runtime'},load(id){if(id==='\0cache-fixture-runtime')return mock}},vue()],server:{host:'127.0.0.1',port:0}})
await server.listen();process.stdout.write(JSON.stringify({url:server.resolvedUrls.local[0]})+'\n')
for(const signal of ['SIGINT','SIGTERM'])process.on(signal,async()=>{await server.close();process.exit(0)})
