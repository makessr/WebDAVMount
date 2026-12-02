候选引擎：替换保存（-collection3-replace1）
=========================================

目标：应用用「写临时文件再改名到目标」的方式保存时，目标已存在也不会被盲目覆盖；
只覆盖挂载应用自己读过的那个版本；服务器语义不满足时维持原来的拒绝行为。

文件对应关系（overlay 映射到 rclone 源码树）：
  WEBDAV-REPLACE.txt        -> backend/webdav/webdavmount_replace_candidate.go（新文件）
  WEBDAV-REPLACE-TEST.txt   -> backend/webdav/webdavmount_replace_internal_test.go（新文件）
  VFS-REPLACE-BODY.txt      -> vfs-webdavmount_move_candidate.go 的增量（collection3 之上）
  CACHE-REPLACE-BODY.txt    -> vfs-vfscache-webdavmount_move_candidate.go 的增量（collection3 之上）
  REPLACE-SAVE.txt          -> 候选目录的说明文件，随构建产物发布

构建：
  scripts\build-engine-writeback-candidate.ps1 -WorkDirectory <下载的 rclone 源> `
      -OutputDirectory <产物目录> -WithReplaceSave
  -WithReplaceSave 隐含 -WithProtectedCollections；产出版本号后缀为
  webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection3-replace1。

机制（backend/webdav/webdavmount_replace_candidate.go）：
  1. 每个 Fs 首次替换前用探针文件验证服务器：目标被占时 Overwrite:F 必须被拒；
     If-Match 过期必须被拒（412）；正确 If-Match 才能完成。任一不满足即永久退回 EPERM。
  2. 比对目标当前版本与应用上次读到的版本（item.info.WriteBase），不一致报写冲突。
  3. MOVE 目标 -> 目标.wdm-replace-<nonce>（If-Match: 读到的版本, Overwrite: F）。
  4. MOVE 源   -> 目标（If-Match: 源版本, Overwrite: F）；失败则把备份移回并报冲突。
  5. 确认新版本生效、源已消失后 DELETE 备份（If-Match）；清理失败只留临时文件。

已复现：同一脚本连续两次构建的 rclone.exe sha256 相同
  11ce1e26f16cb10c4f6ea502023ce7202609e1c38cf0bdf2c00cea4fe0aecaca

验证：
  go test -overlay overlay.json -run TestWebDAVMountReplace ./backend/webdav
  go vet    -overlay overlay.json ./backend/webdav ./vfs

尚未完成：
  - 真实 Nextcloud 服务器与原生 ARM64 的验收。
  - WinFsp 层的替换保存验收用例（客户端目前只有引擎内假服务器单测）。
