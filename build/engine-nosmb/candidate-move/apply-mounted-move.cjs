
const fs=require('node:fs'), path=require('node:path')
const [engine, root, build] = process.argv.slice(2)
const original=JSON.parse(fs.readFileSync(path.join(root,'overlay.json'),'utf8').replace(/^\uFEFF/,''))
function patch(name, getText) {
 const file=path.join(engine,name)
 const out=path.join(build,name.replaceAll('/','-'))
 const source=fs.existsSync(file)?fs.readFileSync(file,'utf8').replaceAll('\r\n','\n'):''
 fs.writeFileSync(out,getText(source))
 original.Replace[file]=out
}
function replace(s,a,b){
 if(s.split(a).length!==2)throw Error('Unexpected engine source anchor '+a)
 return s.replace(a,()=>b)
}
function read(file){return fs.readFileSync(path.join(__dirname,file),'utf8')}
patch('backend/webdav/webdavmount_move_candidate.go',()=>read('WEBDAV-MOVE.txt').replace('"github.com/rclone/rclone/lib/rest"','"github.com/rclone/rclone/fs"\n"github.com/rclone/rclone/lib/rest"')+
 '\nfunc (f *Fs) WebDAVMountRenameFile(ctx context.Context, src fs.Object, name string) error {\n source, ok := src.(*Object)\n if !ok { return errProtectedRenameUnsupported }\n return f.protectedRenameFile(ctx, source, name)\n}\n')
patch('vfs/webdavmount_move_candidate.go',()=>read('VFS-MOVE.txt'))
patch('vfs/vfs.go',s=>{
 s=replace(s,'type VFS struct {','type VFS struct {\n\tprotectedRenameBlocked sync.Map')
 return replace(s,'\tout["inUse"] = vfs.inUse.Load()', '\tout["inUse"] = vfs.inUse.Load()\n\tblockedRenames := 0\n\tvfs.protectedRenameBlocked.Range(func(_, _ any) bool { blockedRenames++; return true })\n\tout["protectedRenameBlocked"] = blockedRenames')
})
patch('vfs/vfscache/webdavmount_move_candidate.go',()=>read('CACHE-MOVE.txt'))
patch('cmd/cmount/fs.go',s=>{
 s=replace(s,'destroyed atomic.Int32','destroyed atomic.Int32\n\tprotectedMoveMu sync.RWMutex\n\tprotectedMove bool')
 s=replace(s,'\treturn fsys\n}', '\tif fs, ok := fsys.f.(interface{ WebDAVMountProtectedWrite() bool }); ok {\n\t\tfsys.protectedMove = fs.WebDAVMountProtectedWrite()\n\t}\n\treturn fsys\n}')
 for (const method of [
  'OpenEx(path string, fi *fuse.FileInfo_t)',
  'CreateEx(filePath string, mode uint32, fi *fuse.FileInfo_t)',
  'Truncate(path string, size int64, fh uint64)',
  'Release(path string, fh uint64)',
  'Mkdir(dirPath string, mode uint32)',
  'Utimens(path string, tmsp []fuse.Timespec)',
  'Flush(path string, fh uint64)'
 ]) {
  const head='func (fsys *FS) '+method+' (errc int) {'
  s=replace(s,head,head+'\n\tif fsys.protectedMove {\n\t\tfsys.protectedMoveMu.RLock()\n\t\tdefer fsys.protectedMoveMu.RUnlock()\n\t}')
 }
 return replace(s,'\treturn translateError(fsys.VFS.Rename(oldPath, newPath))',
  '\tif fsys.protectedMove {\n\t\tif !fsys.protectedMoveMu.TryLock() { return -fuse.EBUSY }\n\t\tdefer fsys.protectedMoveMu.Unlock()\n\t\treturn translateError(fsys.VFS.WebDAVMountRename(oldPath,newPath))\n\t}\n\treturn translateError(fsys.VFS.Rename(oldPath, newPath))')
})
fs.writeFileSync(path.join(build,'overlay.json'),JSON.stringify(original))
