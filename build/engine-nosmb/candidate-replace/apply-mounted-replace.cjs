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
  if (text.split(before).length !== 2) throw Error('Missing unique replace anchor: ' + before.slice(0, 48))
  return text.replace(before, () => after)
}
function sourceText(name) {
  return fs.readFileSync(path.join(__dirname, name), 'utf8').replaceAll('\r\n', '\n')
}

const occupied =
  '\tcaseOnly := dir == targetDir && strings.EqualFold(file.Name(), newName)\n' +
  '\tif found, err := targetDir.stat(newName); err != ENOENT {\n' +
  '\t\tif err == nil {\n' +
  '\t\t\tif !caseOnly || found != node {\n' +
  '\t\t\t\treturn EEXIST\n' +
  '\t\t\t}\n' +
  '\t\t} else {\n' +
  '\t\t\treturn err\n' +
  '\t\t}\n' +
  '\t}'
const replacing =
  '\tcaseOnly := dir == targetDir && strings.EqualFold(file.Name(), newName)\n' +
  '\tif found, err := targetDir.stat(newName); err != ENOENT {\n' +
  '\t\tif err != nil {\n' +
  '\t\t\treturn err\n' +
  '\t\t}\n' +
  '\t\tif caseOnly {\n' +
  '\t\t\tif found != node {\n' +
  '\t\t\t\treturn EEXIST\n' +
  '\t\t\t}\n' +
  '\t\t} else if err := vfs.protectedReplace(dir, targetDir, file, found, newName); err != nil {\n' +
  '\t\t\treturn err\n' +
  '\t\t} else {\n' +
  '\t\t\treturn nil\n' +
  '\t\t}\n' +
  '\t}'

patch('backend/webdav/webdavmount_replace_candidate.go', () => sourceText('WEBDAV-REPLACE.txt'))
patch('backend/webdav/webdavmount_replace_internal_test.go', () => sourceText('WEBDAV-REPLACE-TEST.txt'))
patch('vfs/webdavmount_move_candidate.go', text => replace(text, occupied, replacing) + '\n' + sourceText('VFS-REPLACE-BODY.txt'))
patch('vfs/vfscache/webdavmount_move_candidate.go', text => {
  const tail = '\treturn cachePathAbsent(c.toOSPath(source)) && cachePathAbsent(c.toOSPathMeta(source))\n}'
  const at = text.lastIndexOf(tail)
  if (at < 0 || text.indexOf(tail, at + 1) >= 0) throw Error('Missing unique replace anchor: ' + tail.slice(0, 48))
  const rest = text.slice(at + tail.length).replace(/^\n+/, '')
  return text.slice(0, at + tail.length) + '\n\n' + sourceText('CACHE-REPLACE-BODY.txt') + rest
})

fs.writeFileSync(path.join(output, 'overlay.json'), JSON.stringify(overlay))
