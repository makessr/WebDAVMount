import {createServer} from 'vite'
import vue from '@vitejs/plugin-vue'
import path from 'node:path'
const root=path.resolve(import.meta.dirname)
const server=await createServer({root,configFile:false,plugins:[vue()],resolve:{alias:{'@wailsio/runtime':path.resolve(root,'../testdata/startup-ui-runtime.mjs')}},server:{host:'127.0.0.1',port:5195,strictPort:true}})
await server.listen()
console.log('Synthetic resilience UI: http://127.0.0.1:5195')
