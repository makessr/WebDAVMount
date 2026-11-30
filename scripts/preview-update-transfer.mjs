// Synthetic UI fixture only; never reads a real update feed or user profile.
import {createServer} from '../frontend/node_modules/vite/dist/node/index.js'
import vue from '../frontend/node_modules/@vitejs/plugin-vue/dist/index.mjs'
import {fileURLToPath} from 'node:url'
const root=fileURLToPath(new URL('../frontend/',import.meta.url))
const mock=String.raw`
let state={configured:true,state:'available',message:'已保留下载进度，可继续下载',currentVersion:'0.27.0 UI测试',availableVersion:'999.0.0',resumeAvailable:true,resumedBytes:8*1024*1024,downloadedBytes:8*1024*1024,totalBytes:20*1024*1024}
let timer,resolveDownload,rejectDownload,start
export const Call={ByName:async(full,...args)=>{
 const name=full.split('.').at(-1)
 if(name==='Snapshot')return {version:'0.27.0 UI测试',profiles:[],mounts:[],engineOnline:true}
 if(name==='LoginStartupInfo')return {available:true,enabled:false,executable:'隔离界面测试'}
 if(name==='AutoRecoveryInfo')return {enabled:false,active:false,state:'disabled',message:'已关闭'}
 if(name==='MaintenanceInfo')return {settings:{remoteChecks:false,engineWatchdog:false},connections:{}}
 if(name==='UpdateInfo'||name==='CheckForUpdates')return structuredClone(state)
 if(name==='ClearUpdateDownloadCache'){state={...state,state:'available',message:'下载缓存已清理，已保存的安装包保留',resumedBytes:0,downloadedBytes:0,resumeAvailable:false};return structuredClone(state)}
 if(name==='CancelOperation'){
  clearInterval(timer);state={...state,state:'available',message:'下载已暂停，已完成分段保留，可稍后继续',resumeAvailable:true,resumedBytes:Math.floor(state.downloadedBytes/(2*1024*1024))*2*1024*1024,bytesPerSecond:0};state.downloadedBytes=state.resumedBytes;rejectDownload?.(Error('操作已取消'));return null
 }
 if(name==='DownloadUpdate'){
  start=Date.now();const retained=state.resumedBytes||0
  state={...state,state:'downloading',message:'正在下载更新包',downloadMode:'ranges',connections:4,retryCount:1,networkBytes:0,downloadedBytes:retained,resumeAvailable:false,resumedBytes:retained}
  return new Promise((resolve,reject)=>{resolveDownload=resolve;rejectDownload=reject;timer=setInterval(()=>{
   state.networkBytes+=256*1024;state.downloadedBytes=Math.min(state.totalBytes,retained+state.networkBytes);state.bytesPerSecond=512*1024;state.elapsedSeconds=(Date.now()-start)/1000;state.remainingSeconds=(state.totalBytes-state.downloadedBytes)/state.bytesPerSecond
   if(state.downloadedBytes===state.totalBytes){clearInterval(timer);state.state='verifying';state.message='正在校验';setTimeout(()=>{state={...state,state:'downloaded',downloadedPath:'F:\\测试下载\\synthetic-setup.exe',message:'已下载并校验'};resolveDownload(structuredClone(state))},1500)}
  },500)})
 }
 throw Error('Unexpected fixture API: '+name)
}}
`
const server=await createServer({root,configFile:false,plugins:[{name:'synthetic-update-runtime',enforce:'pre',resolveId(id){if(id==='@wailsio/runtime')return '\0update-fixture-runtime'},load(id){if(id==='\0update-fixture-runtime')return mock}},vue()],server:{host:'127.0.0.1',port:0}})
await server.listen();process.stdout.write(JSON.stringify({url:server.resolvedUrls.local[0]})+'\n')
for(const signal of ['SIGINT','SIGTERM'])process.on(signal,async()=>{await server.close();process.exit(0)})
