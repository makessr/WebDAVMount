const fs=require('node:fs'), path=require('node:path')
const [engine, root, build] = process.argv.slice(2)
const original=JSON.parse(fs.readFileSync(path.join(root,'overlay.json'),'utf8').replace(/^\uFEFF/,''))
function read(file){return fs.readFileSync(path.join(__dirname,file),'utf8')}
function current(name){
 const destination=path.join(engine,name)
 const previous=original.Replace[destination]
 return fs.readFileSync(previous||destination,'utf8').replaceAll('\r\n','\n')
}
function candidate(name, text){
 const out=path.join(build,name.replaceAll('/','-'))
 fs.writeFileSync(out,text)
 original.Replace[path.join(engine,name)]=out
}
function patch(name, getText){
 const out=path.join(build,name.replaceAll('/','-'))
 fs.writeFileSync(out,getText(current(name)))
 original.Replace[path.join(engine,name)]=out
}
function replace(s,a,b){
 if(s.split(a).length!==2)throw Error('Unexpected engine source anchor '+JSON.stringify(a))
 return s.replace(a,()=>b)
}
for (const [fixture, name] of [
 ['SFTP-CREATE','backend/sftp/mountbridge_create_candidate.go'],
 ['SFTP-CREATE-TEST','backend/sftp/mountbridge_create_candidate_test.go'],
 ['SFTP-MOUNT','backend/sftp/mountbridge_create_mount.go'],
 ['SFTP-CACHE','vfs/vfscache/mountbridge_create_cache.go'],
 ['SFTP-CREATE-UNIT-TEST','backend/sftp/mountbridge_create_unit_test.go'],
 ['SFTP-UPDATE','backend/sftp/mountbridge_update_candidate.go'],
 ['SFTP-UPDATE-UNIT-TEST','backend/sftp/mountbridge_update_unit_test.go']
]) candidate(name, read(fixture+'.txt'))

patch('backend/sftp/sftp.go', s=>{
 for (const method of [
  'func (f *Fs) Put(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) (fs.Object, error) {',
  'func (f *Fs) PutStream(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) (fs.Object, error) {',
  'func (f *Fs) Move(ctx context.Context, src fs.Object, remote string) (fs.Object, error) {'
 ]) s=replace(s,method,method+'\n    if f.WebDAVMountProtectedWrite() { return nil, errSFTPPublishUnsupported }')
 for (const method of [
  'func (f *Fs) Mkdir(ctx context.Context, dir string) error {',
  'func (f *Fs) Rmdir(ctx context.Context, dir string) error {',
  'func (f *Fs) DirMove(ctx context.Context, src fs.Fs, srcRemote, dstRemote string) error {'
 ]) s=replace(s,method,method+'\n    if f.WebDAVMountProtectedWrite() { return errSFTPPublishUnsupported }')
 for (const method of [
  'func (o *Object) Remove(ctx context.Context) error {',
  'func (o *Object) Update(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) error {'
 ]) s=replace(s,method,method+'\n    if o.fs.WebDAVMountProtectedWrite() { return errSFTPPublishUnsupported }')
 s=replace(s,'func (o *Object) SetModTime(ctx context.Context, modTime time.Time) error {',
  'func (o *Object) SetModTime(ctx context.Context, modTime time.Time) error {\n    if o.fs.WebDAVMountProtectedWrite() { return nil }')
 return replace(s,'for _, info := range infos {',
  'for _, info := range infos {\n    if f.WebDAVMountProtectedWrite() && isSFTPCreateStage(info.Name()) { continue }')
})

patch('vfs/file.go', s=>replace(s,'// Open the correct sort of handle',`    if backend, ok := f.Fs().(interface{ WebDAVMountSFTPCreateScope() string }); write && ok && backend.WebDAVMountSFTPCreateScope() != "" {
        cache := f.VFS().cache
        if f.DirEntry() != nil || cache == nil || f.VFS().Opt.CacheMode < vfscommon.CacheModeWrites || cache.SFTPCreatePending(f.CachePath()) {
            return nil, EPERM
        }
    }
    // Open the correct sort of handle`))

patch('vfs/vfscache/cache.go', s=>{
 s=replace(s,'type Cache struct {','type Cache struct {\n    sftpStaging string')
 return replace(s,'metaRoot:   metaOSPath,','metaRoot:   metaOSPath,\n        sftpStaging: file.UNCPath(filepath.Join(parentOSPath, ".mountbridge-sftp-create")),')
})

patch('vfs/vfscache/item.go', s=>{
 s=replace(s,'type Item struct {','type Item struct {\n    sftpWriteRunning bool')
 s=replace(s,'out, err := os.Create(osPathMeta)','if item.c.sftpCreateJournal(item.name) != "" { return item.c.saveSFTPCacheMetadata(osPathMeta, item.info) }\n    out, err := os.Create(osPathMeta)')
 s=replace(s,'func (item *Item) _store(ctx context.Context, storeFn StoreFn) (err error) {','func (item *Item) _store(ctx context.Context, storeFn StoreFn) (err error) {\n    sftpJournal := item.c.sftpCreateJournal(item.name)')
 s=replace(s,'unlockMutexForCall(&item.mu, func() {\n\t\t\tif guarded, ok := item.c.fremote',`        if sftpJournal != "" {
            if item.opens != 0 || item.sftpWriteRunning || !absent {
                return errors.New("protected SFTP write requires a closed new file")
            }
            if err := item.syncSFTPPending(cacheObj.Size()); err != nil {
                return err
            }
            if err := createDir(item.c.sftpStaging); err != nil {
                return err
            }
            item.sftpWriteRunning = true
            defer func() { item.sftpWriteRunning = false }()
        }
        unlockMutexForCall(&item.mu, func() {
            if sftpJournal != "" {
                backend := item.c.fremote.(interface{
                    WebDAVMountSFTPWriteback(context.Context, string, bool, fs.Object, string) (fs.Object, error)
                })
                o, err = backend.WebDAVMountSFTPWriteback(ctx, name, absent, cacheObj, sftpJournal)
                return
            }
            if guarded, ok := item.c.fremote`)
 s=replace(s,'// Show item is clean and is eligible for cache removal\n\titem.info.Dirty = false',`    // Show item is clean and is eligible for cache removal
    if sftpJournal != "" {
        item.info.WriteNew = false
    }
    item.info.Dirty = false`)
 s=replace(s,'err = item._save()\n\tif err != nil {\n\t\tfs.Errorf(item.name, "vfs cache: failed to write metadata file: %v", err)',`    err = item._save()
    if err != nil {
        if sftpJournal != "" {
            item.info.Dirty, item.info.WriteNew = true, true
            return err
        }
        fs.Errorf(item.name, "vfs cache: failed to write metadata file: %v", err)`)
 return replace(s,'// defer log.Trace(o, "item=%p", item)("err=%v", &err)\n\titem.mu.Lock()\n\tdefer item.mu.Unlock()',`    // defer log.Trace(o, "item=%p", item)("err=%v", &err)
    item.mu.Lock()
    defer item.mu.Unlock()
    if item.sftpWriteRunning {
        return errors.New("protected SFTP upload is using the cache")
    }`)
})

fs.writeFileSync(path.join(build,'overlay.json'),JSON.stringify(original))
