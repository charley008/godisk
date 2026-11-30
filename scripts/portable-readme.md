# goDisk Windows x64 便携版

解压整个 ZIP，双击 `goDisk.exe`，在 Windows 用户账户控制（UAC）提示中确认管理员权限。保留 `diskspd` 目录与 EXE 的相对位置。

## 磁盘健康

- 点击顶部的磁盘卡片查看 SMART 属性。健康数据启动时采集，随后每 30 秒刷新一次。通过「文件」菜单可以导入或导出 NVMe 健康快照。
- 支持直连 NVMe、直连 SATA/ATA、标准 SAT（USB 转 SATA）及常见 Realtek、ASMedia、JMicron 的 USB 转 NVMe 硬盘盒。读取 USB SMART 需要硬盘盒固件开放相应透传命令。

## 性能测试

- 选择本地盘符与测试文件大小。默认测试顺序及随机读，写入项目可单独启用。测试结束或正常取消时，goDisk 会清理测试文件。
- 测速使用随包附带的 Microsoft DiskSpd 2.3。历史记录保存在 `%APPDATA%\goDisk\history.sqlite`。 [第三方许可](THIRD_PARTY_NOTICES.txt)
