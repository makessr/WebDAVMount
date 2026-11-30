// Actual Vue UI with synthetic, in-memory Wails responses only.
import {createServer} from '../frontend/node_modules/vite/dist/node/index.js'
import vue from '../frontend/node_modules/@vitejs/plugin-vue/dist/index.mjs'
import {fileURLToPath} from 'node:url'
const root=fileURLToPath(new URL('../frontend/',import.meta.url))
const mock=String.raw`
let seq=0;const saved={one:[],two:[{id:'other',name:'另一个网盘目录',path:'独立目录'}]}
export const Call={ByName:async(full,...args)=>{
 const name=full.split('.').at(-1)
 if(name==='Snapshot')return {version:'0.31.0 UI测试',profiles:[{id:'one',name:'测试网盘',drive:'W:',url:'https://dav.example.test/'},{id:'two',name:'另一个网盘',drive:'V:',url:'https://other.example.test/'}],mounts:[],engineOnline:true}
 if(name==='DirectoryFavorites')return structuredClone(saved[args[0]])
 if(name==='SaveDirectoryFavorite'){const [id,item]=args;if(item.id){const i=saved[id].findIndex(x=>x.id===item.id);saved[id][i]={...item}}else saved[id].push({...item,id:'f'+(++seq)});return structuredClone(saved[id])}
 if(name==='MoveDirectoryFavorite'){const [id,key,delta]=args,i=saved[id].findIndex(x=>x.id===key);[saved[id][i],saved[id][i+delta]]=[saved[id][i+delta],saved[id][i]];return structuredClone(saved[id])}
 if(name==='RemoveDirectoryFavorite'){const [id,key]=args;saved[id]=saved[id].filter(x=>x.id!==key);return structuredClone(saved[id])}
 if(name==='Browse'){const [id,path]=args;if(path==='不可访问')throw Error('目录无法读取，原浏览位置保留');return {list:path?[{Name:'报告.txt',Path:path+'/报告.txt',IsDir:false,Size:1000}]:[{Name:'资料',Path:'资料',IsDir:true,Size:0},{Name:'照片',Path:'照片',IsDir:true,Size:0}]}}
 throw Error('Unexpected favorites fixture API: '+name)
}}
`
const server=await createServer({root,configFile:false,plugins:[{name:'favorites-runtime',enforce:'pre',resolveId(id){if(id==='@wailsio/runtime')return '\0favorites-fixture'},load(id){if(id==='\0favorites-fixture')return mock}},vue()],server:{host:'127.0.0.1',port:0}})
await server.listen();process.stdout.write(JSON.stringify({url:server.resolvedUrls.local[0]})+'\n')
for(const signal of ['SIGINT','SIGTERM'])process.on(signal,async()=>{await server.close();process.exit(0)})
