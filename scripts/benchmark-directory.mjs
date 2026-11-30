import {performance} from 'node:perf_hooks'
import {writeFile} from 'node:fs/promises'
import assert from 'node:assert/strict'
import {sortDirectory,filterDirectory} from '../frontend/src/directory-view.ts'
import {directoryPage} from '../frontend/src/directory-page.ts'
const entries=Array.from({length:100000},(_,i)=>({Name:`文件${i}.txt`,Path:`文件${i}.txt`,Size:i*1001,IsDir:i%50===0,ModTime:i%17===0?null:new Date(Date.UTC(2026,0,1)+i*1000).toISOString()}))
const results=[]
for(const order of ['nameAsc','nameDesc','sizeAsc','sizeDesc','modifiedAsc','modifiedDesc']){
 const start=performance.now(),sorted=sortDirectory(entries,order),sortMs=performance.now()-start
 assert.equal(sorted.length,100000)
 let files=false;for(const entry of sorted){if(!entry.IsDir)files=true;else assert.equal(files,false)}
 const queryStart=performance.now(),filtered=filterDirectory(sorted,'文件100'),filterMs=performance.now()-queryStart
 assert.ok(filtered.every(e=>e.Name.includes('文件100')))
 const page=directoryPage(sorted,500);assert.equal(page.items.length,200);assert.equal(page.total,100000)
 results.push({order,sortMs:Number(sortMs.toFixed(2)),filterMs:Number(filterMs.toFixed(2)),matches:filtered.length})
}
assert.equal(entries[0].Name,'文件0.txt')
const report={date:new Date().toISOString(),entries:entries.length,status:'PASS',scope:'Node execution on this computer; not a WebView frame-rate measurement',results}
const output=new URL('../testdata/directory-benchmark-100k.json',import.meta.url)
await writeFile(output,JSON.stringify(report,null,2),{flag:'wx'})
console.log(JSON.stringify(report))
