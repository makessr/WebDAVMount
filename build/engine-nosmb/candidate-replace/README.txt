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
  -WithReplaceSave 隐含 -WithProtectedCollections；产物版本号后缀为
  webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection3-replace1。

机制（backend/webdav/webdavmount_replace_candidate.go）：
  1. 每个 Fs 首次替换前用探针文件验证服务器：目标被占时 Overwrite:F 必须被拒；
     If-Match 过期必须被拒（412）；正确 If-Match 才能完成。任一不满足即永久退回 EPERM。
  2. 比对目标当前版本与应用上次读到的版本（item.info.WriteBase），不一致报写冲突。
  3. MOVE 目标 -> 目标.wdm-replace-<nonce>（If-Match: 读到的版本, Overwrite: F）。
  4. 源已上传：MOVE 源 -> 目标（If-Match: 源版本, Overwrite: F）。
     源尚未上传（保存时改名的主路径）：先把缓存内容 PUT 到 目标.wdm-stage-<nonce>
     （If-None-Match: *），再 MOVE 暂存文件 -> 目标（If-Match: 暂存版本, Overwrite: F）；
     事先取消该缓存的写回排队，失败则恢复为脏数据。
  5. 确认新版本生效、源已消失后 DELETE 备份（If-Match）；清理失败只留临时文件。

验证（在产物目录的 source 下执行）：
  go test -overlay overlay.json -run TestWebDAVMountReplace ./backend/webdav
  go test -overlay overlay.json ./vfs/vfscache
  go vet    -overlay overlay.json ./backend/webdav ./vfs/vfscache

WinFsp 层验收（客户端仓库，指向本产物）：
  $env:WEBDAVMOUNT_REPLACE_ENGINE = '<产物目录>\rclone.exe'
  go test -run TestNextcloudReplaceSaveWinFsp ./desktop/windows

尚未完成：
  - 真实 Nextcloud 服务器与原生 ARM64 的验收（WinFsp 用例用的是进程内假服务器）。