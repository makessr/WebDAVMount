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
function sourceText(name) {
  return fs.readFileSync(path.join(__dirname, name), 'utf8').replaceAll('\r\n', '\n')
}

patch('backend/webdav/webdavmount_collection_change_candidate.go', () => sourceText('WEBDAV-COLLECTION-CHANGE.txt'))
patch('backend/webdav/webdavmount_collection4_internal_test.go', () => sourceText('WEBDAV-COLLECTION4-TEST.txt'))
patch('backend/webdav/webdavmount_collection4_flow_test.go', () => sourceText('WEBDAV-COLLECTION4-FLOW-TEST.txt'))

fs.writeFileSync(path.join(output, 'overlay.json'), JSON.stringify(overlay))