// Actual Vue app, synthetic Wails responses. No remote service or user data.
import {createServer} from '../frontend/node_modules/vite/dist/node/index.js'
import vue from '../frontend/node_modules/@vitejs/plugin-vue/dist/index.mjs'
import {fileURLToPath} from 'node:url'
const root=fileURLToPath(new URL('../frontend/',import.meta.url))
const mock=String.raw`
const rows=Array.from({length:260},(_,i)=>({Path:'资料/报告'+String(i).padStart(3,'0')+'.txt',Name:'报告'+String(i).padStart(3,'0')+'.txt',IsDir:false,Size:1024+i,ModTime:'2026-11-17T12:00:00Z'}))
let state={active:false,phase:'idle',message:''},timer,finish
export const Call={ByName:async(full,...args)=>{
 const name=full.split('.').at(-1)
 if(name==='Snapshot')return {version:'0.30.0 UI测试',profiles:[{id:'fixture',name:'测试网盘',drive:'W:',url:'https://dav.example.test/',user:'界面测试'}],mounts:[],engineOnline:true}
 if(name==='Browse')return {list:args[1]==='资料'?rows:[{Name:'资料',Path:'资料',IsDir:true,Size:0}]}
 if(name==='RemoteSearchProgress')return {...state,items:undefined}
 if(name==='RemoteSearchResults')return structuredClone(state)
 if(name==='ClearRemoteSearch'){state={active:false,phase:'idle',message:''};return null}
 if(name==='CancelOperation'){clearInterval(timer);state={...state,active:false,phase:'cancelled',message:'搜索已停止，已找到的结果保留，结果不完整',items:rows.slice(0,Math.min(10,state.matched||0))};finish?.(structuredClone(state));return null}
 if(name==='SearchRemote'){
  const request=args[0];state={active:true,phase:'searching',message:'正在读取目录并搜索名称…',profileId:'fixture',base:request.base,query:request.query,directories:0,scanned:0,matched:0}
  return new Promise(resolve=>{finish=resolve;timer=setInterval(()=>{state.directories++;state.scanned+=52;state.matched+=52;if(state.directories===5){clearInterval(timer);state={...state,active:false,phase:'done',message:'搜索完成',items:rows};resolve(structuredClone(state))}},350)})
 }
 throw Error('Unexpected fixture API: '+name)
}}
`
const server=await createServer({root,configFile:false,plugins:[{name:'search-runtime',enforce:'pre',resolveId(id){if(id==='@wailsio/runtime')return '\0search-fixture'},load(id){if(id==='\0search-fixture')return mock}},vue()],server:{host:'127.0.0.1',port:0}})
await server.listen();process.stdout.write(JSON.stringify({url:server.resolvedUrls.local[0]})+'\n')
for(const signal of ['SIGINT','SIGTERM'])process.on(signal,async()=>{await server.close();process.exit(0)})
