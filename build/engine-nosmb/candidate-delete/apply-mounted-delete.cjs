const fs = require('node:fs')
const path = require('node:path')
const [source, engine, output] = process.argv.slice(2)
const overlay = JSON.parse(fs.readFileSync(path.join(engine, 'overlay.json'), 'utf8').replace(/^\uFEFF/, ''))
function patch(name, transform) {
  const original = path.join(source, name)
  const input = overlay.Replace[original] ?? original
  const generated = path.join(output, name.replaceAll('/', '-'))
  const text = fs.existsSync(input) ? fs.readFileSync(input, 'utf8').replaceAll('\r\n', '\n') : ''
  fs.writeFileSync(generated, transform(text))
  overlay.Replace[original] = generated
}
function replace(text, before, after) {
  if (text.split(before).length !== 2) throw Error('Missing unique source anchor: ' + before)
  return text.replace(before, () => after)
}
function sourceText(name) { return fs.readFileSync(path.join(__dirname, name), 'utf8') }
patch('backend/webdav/webdavmount_delete_candidate.go', () => {
  let text = sourceText('WEBDAV-DELETE.txt')
  text = replace(text, '"github.com/rclone/rclone/lib/rest"', '"github.com/rclone/rclone/fs"\n\t"github.com/rclone/rclone/lib/rest"')
  text = replace(text, 'errors.New("protected delete unconfirmed: verify the remote file before retrying")', 'deleteOutcomeUnknown{}')
  return text + '\n' +
    'type deleteOutcomeUnknown struct{}\n\n' +
    'func (deleteOutcomeUnknown) Error() string { return "protected delete unconfirmed: verify the remote file before retrying" }\n' +
    'func (deleteOutcomeUnknown) WebDAVMountDeleteOutcomeUnknown() {}\n\n' +
    'func (f *Fs) WebDAVMountDeleteFile(ctx context.Context, entry fs.Object) error {\n' +
    '\tsource, ok := entry.(*Object)\n\tif !ok { return errDeleteUnsupported }\n' +
    '\treturn f.protectedDeleteFile(ctx, source)\n}\n'
})
patch('vfs/webdavmount_delete_candidate.go', () => sourceText('VFS-DELETE.txt'))
patch('vfs/vfs.go', text => {
  text = replace(text, 'protectedRenameBlocked sync.Map', 'protectedRenameBlocked sync.Map\n\tprotectedDeleteResults sync.Map')
  return replace(text, 'out["protectedRenameBlocked"] = blockedRenames', 'out["protectedRenameBlocked"] = blockedRenames\n\tout["protectedDeleteResults"] = vfs.protectedDeleteStats()')
})
patch('backend/webdav/webdavmount_move_candidate.go', text => {
  text = replace(text, 'func (f *Fs) protectedRenameFile(ctx context.Context, source *Object, newName string) error {',
    'func (f *Fs) protectedRenameFile(ctx context.Context, source *Object, destination string) error {')
  text = replace(text, '!validRenameLeaf(newName)', '!protectedMovePath(destination)')
  const oldDestination = '\tif strings.EqualFold(path.Base(oldPath), newName) {\n\t\treturn errProtectedRenameUnsupported\n\t}\n\tdst := path.Join(path.Dir(oldPath), newName)\n\tif err := f.verifyProtectedMove(ctx, oldPath); err != nil {'
  text = replace(text, oldDestination,
   '\tif oldPath == destination {\n\t\treturn errProtectedRenameUnsupported\n\t}\n\tif err := f.verifyProtectedMove(ctx, oldPath, destination); err != nil {')
  text = replace(text, 'f.protectedMove(ctx, oldPath, dst, baseTag)', 'f.protectedMove(ctx, oldPath, destination, baseTag)')
  const successful = '\tif err != nil || !writeStatus(resp, http.StatusCreated) {\n\t\treturn errProtectedRenameUnconfirmed\n\t}\n\treturn nil\n}'
  text = replace(text, successful, successful.replace('\treturn nil', '\tif strings.EqualFold(oldPath, destination) {\n\t\toldStatus, _ := f.deleteVersion(ctx, oldPath)\n\t\t_, targetTag := f.deleteVersion(ctx, destination)\n\t\tif oldStatus != http.StatusNotFound || targetTag == "" {\n\t\t\treturn errProtectedRenameUnconfirmed\n\t\t}\n\t}\n\treturn nil'))
  text = replace(text, 'func validRenameLeaf(name string) bool {',
    'func protectedMovePath(name string) bool {\n\treturn name == path.Clean(name) && !strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "../") &&\n\t\t!strings.ContainsAny(name, "\\\\\\x00") && validRenameLeaf(path.Base(name))\n}\n\nfunc validRenameLeaf(name string) bool {')
  text = replace(text, 'verifyProtectedMove(ctx context.Context, original string)', 'verifyProtectedMove(ctx context.Context, original, destination string)')
  const probes = '\tparent, extension := path.Dir(original), path.Ext(original)\n\tfrom := path.Join(parent, prefix+"-source"+extension)\n\toccupied := path.Join(parent, prefix+"-occupied"+extension)\n\tfree := path.Join(parent, prefix+"-free"+extension)'
  return replace(text, probes,
   '\tfrom := path.Join(path.Dir(original), prefix+"-source"+path.Ext(original))\n\tdest, ext := path.Dir(destination), path.Ext(destination)\n\toccupied := path.Join(dest, prefix+"-occupied"+ext)\n\tfree := path.Join(dest, prefix+"-free"+ext)\n\tif strings.EqualFold(original, destination) {\n\t\tfree = path.Join(dest, strings.ToUpper(path.Base(from)))\n\t}')
})
patch('vfs/webdavmount_move_candidate.go', text => {
  text = replace(text, 'if blocked {', 'if blocked || vfs.protectedDeleteNeedsReview(sourceKey) {')
  text = replace(text, 'dir != targetDir || strings.EqualFold(oldName, newName) || !protectedWindowsRenameLeaf(newName)', '!protectedWindowsRenameLeaf(newName)')
  text = replace(text, 'if err := dir.checkName(newName)', 'if err := targetDir.checkName(newName)')
  const checkTarget = '\tif _, err := dir.stat(newName); err != ENOENT {\n\t\tif err == nil {\n\t\t\treturn EEXIST\n\t\t}\n\t\treturn err\n\t}'
  text = replace(text, checkTarget, '\tif dir == targetDir && file.Name() == newName {\n\t\treturn EPERM\n\t}\n\tcaseOnly := dir == targetDir && strings.EqualFold(file.Name(), newName)\n\tif found, err := targetDir.stat(newName); err != ENOENT {\n\t\tif err == nil {\n\t\t\tif !caseOnly || found != node {\n\t\t\t\treturn EEXIST\n\t\t\t}\n\t\t} else {\n\t\t\treturn err\n\t\t}\n\t}')
  text = replace(text, 'target := path.Join(dir.Path(), newName)', 'target := path.Join(targetDir.Path(), newName)')
  text = replace(text, '\tif !vfs.cache.WebDAVMountRenameReady(file.CachePath(), target) {', '\tvar cacheReady bool\n\tif caseOnly {\n\t\tcacheReady = vfs.cache.WebDAVMountCaseRenameReady(file.CachePath(), target)\n\t} else {\n\t\tcacheReady = vfs.cache.WebDAVMountRenameReady(file.CachePath(), target)\n\t}\n\tif !cacheReady {')
  text = replace(text, 'backend.WebDAVMountRenameFile(ctx, source, newName)', 'backend.WebDAVMountRenameFile(ctx, source, target)')
  return replace(text, '\tdir.mu.Unlock()\n\tif err != nil {',
    '\tdir.mu.Unlock()\n\tif dir != targetDir {\n\t\ttargetDir.mu.Lock()\n\t\ttargetDir.read = time.Time{}\n\t\ttargetDir.mu.Unlock()\n\t}\n\tif err != nil {')
})
patch('vfs/vfscache/webdavmount_move_candidate.go', text => {
  text = replace(text, 'strings.EqualFold(targetKey, normalized)', '(target != "" && strings.EqualFold(targetKey, normalized))')
  return replace(text, 'return cachePathAbsent(c.toOSPath(target))', 'return target == "" || cachePathAbsent(c.toOSPath(target))') + sourceText('CACHE-CASE-RENAME.txt')
})
patch('cmd/cmount/fs.go', text => {
  const head = 'func (fsys *FS) Unlink(filePath string) (errc int) {'
  return replace(text, head, head + '\n\tif fsys.protectedMove {\n' +
    '\t\tif !fsys.protectedMoveMu.TryLock() { return -fuse.EBUSY }\n' +
    '\t\tdefer fsys.protectedMoveMu.Unlock()\n\t\treturn translateError(fsys.VFS.WebDAVMountDelete(filePath))\n\t}')
})

if (process.argv.includes('--collection')) {
  patch('backend/webdav/webdavmount_collection_candidate.go', () => sourceText('WEBDAV-COLLECTION.txt'))
  patch('backend/webdav/webdavmount_collection_change_candidate.go', () => sourceText('WEBDAV-COLLECTION-CHANGE.txt'))
  patch('vfs/vfscache/webdavmount_collection_cache.go', () => sourceText('CACHE-COLLECTION.txt'))
  patch('vfs/vfscache/webdavmount_collection_journal.go', () => sourceText('CACHE-COLLECTION-JOURNAL.txt'))
  patch('vfs/vfs.go', text => replace(text, 'protectedDeleteResults sync.Map', 'protectedDeleteResults sync.Map\n\tcollectionMu sync.Mutex\n\tprotectedCollectionReviewed []string\n\tWebDAVMountMutationLock sync.RWMutex\n\tcollectionDeletePreview *collectionDeletePreview'))
  patch('vfs/webdavmount_collection_candidate.go', () => sourceText('VFS-COLLECTION.txt'))
  patch('vfs/webdavmount_move_candidate.go', text => replace(text, '\tfile, ok := node.(*File)', '\tif source, ok := node.(*Dir); ok {\n\t\treturn vfs.protectedCollectionChange(dir, source, targetDir, newName)\n\t}\n\tfile, ok := node.(*File)'))
  patch('vfs/webdavmount_delete_candidate.go', text => replace(text, 'counts[deleteUnknown],', 'counts[deleteUnknown],\n\t\t"directoryReview": vfs.collectionReviewCount() != 0,\n\t\t"directoryDelete": true,'))
  patch('cmd/cmount/fs.go', text => {
    const rmdir = 'func (fsys *FS) Rmdir(dirPath string) (errc int) {'
    text = replace(text, '\tprotectedMoveMu sync.RWMutex\n', '').replaceAll('fsys.protectedMoveMu', 'fsys.VFS.WebDAVMountMutationLock')
    return replace(text, rmdir, rmdir + '\n\tif fsys.protectedMove {\n' +
      '\t\tif !fsys.VFS.WebDAVMountMutationLock.TryLock() { return -fuse.EBUSY }\n' +
      '\t\tdefer fsys.VFS.WebDAVMountMutationLock.Unlock()\n\t\treturn translateError(fsys.VFS.WebDAVMountRemoveDirectory(dirPath))\n\t}')
  })
}

fs.writeFileSync(path.join(output, 'overlay.json'), JSON.stringify(overlay))
