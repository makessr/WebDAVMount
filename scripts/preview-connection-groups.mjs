// Isolated actual Vue preview. All Wails responses are synthetic in-memory data.
import {createServer} from '../frontend/node_modules/vite/dist/node/index.js'
import vue from '../frontend/node_modules/@vitejs/plugin-vue/dist/index.mjs'
import {fileURLToPath} from 'node:url'
const root=fileURLToPath(new URL('../frontend/',import.meta.url))
const mock=String.raw`
const profiles=[{id:'one',name:'工作资料网盘',drive:'W:',group:'工作'},{id:'two',name:'项目文档备份',drive:'V:',group:'工作'},{id:'three',name:'家庭照片',drive:'U:',group:'生活'},{id:'four',name:'个人归档',drive:'T:',group:'生活'},{id:'five',name:'临时资料',drive:'S:'},{id:'six',name:'测试连接',drive:'R:'}].map(p=>({...p,url:'https://dav.example.test/',user:'synthetic'}))
let mounts=[]
export const Call={ByName:async(full,...args)=>{
 const name=full.split('.').at(-1)
 if(name==='Snapshot')return structuredClone({version:'0.33.0 UI模拟数据',profiles,mounts,engineOnline:true})
 if(name==='DirectoryFavorites')return []
 if(name==='MoveConnectionsToGroup'){const [ids,group]=args;for(const p of profiles)if(ids.includes(p.id))p.group=group.trim();return}
 if(name==='MoveConnectionInGroup'){const [id,d]=args,i=profiles.findIndex(p=>p.id===id);let j=i+d;while(j>=0&&j<profiles.length&&(profiles[j].group||'')!==(profiles[i].group||''))j+=d;if(j<0||j>=profiles.length)throw Error('已到达组内边界');[profiles[i],profiles[j]]=[profiles[j],profiles[i]];return}
 if(name==='RenameConnectionGroup'){const [old,next]=args;if(next&&next!==old&&profiles.some(p=>p.group===next))throw Error('分组名称已存在');for(const p of profiles)if(p.group===old)p.group=next;return}
 if(name==='MountGroup'||name==='UnmountGroup'){const ids=profiles.filter(p=>(p.group||'')===args[0]);const items=ids.map(p=>({id:p.id,name:p.name,drive:p.drive,state:'success',message:name==='MountGroup'?'已挂载':'已卸载'}));if(name==='MountGroup'){for(const p of ids)if(!mounts.some(m=>m.Fs===p.id+':'))mounts.push({ProfileID:p.id,Fs:p.id+':',MountPoint:p.drive})}else mounts=mounts.filter(m=>!ids.some(p=>m.Fs===p.id+':'));return {items,cancelled:false}}
 if(name==='Browse')return {list:[{Name:'文件夹',Path:'文件夹',IsDir:true,Size:0}]}
 throw Error('Unexpected groups fixture API: '+name)
}}
`
const server=await createServer({root,configFile:false,plugins:[{name:'groups-runtime',enforce:'pre',resolveId(id){if(id==='@wailsio/runtime')return '\0groups-fixture'},load(id){if(id==='\0groups-fixture')return mock}},vue()],server:{host:'127.0.0.1',port:0}})
await server.listen();process.stdout.write(JSON.stringify({url:server.resolvedUrls.local[0],mode:'synthetic in-memory Wails responses'})+'\n')
for(const signal of ['SIGINT','SIGTERM'])process.on(signal,async()=>{await server.close();process.exit(0)})
