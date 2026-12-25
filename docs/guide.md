# 使用指南

## 快捷键

- ⌃⌥H 全部隐藏或恢复，⌃⌥M 切换伪装 / 看盘，两个快捷键可在设置里改。Windows 上是 Ctrl+Alt+H、Ctrl+Alt+M。
- 伪装时按住 ⌥（Windows 是 Alt）临时看真实内容。

## 菜单栏

第一次打开会显示主窗口；之后打开只有菜单栏图标：左键开面板，右键出菜单。Windows 上图标在任务栏的通知区域（可能收在“^”里），鼠标悬停时显示菜单栏标题那行内容。

## 导入

在“设置”里从 VS Code 的 `settings.json` 导入自选、持仓和提醒（默认找 VS Code 用户目录，Windows 上是 `%APPDATA%\Code\User`）。导入是整体替换：先预览条数，确认后先备份再写入，`settings.json` 本身不会被改。

## 数据与卸载

数据在 `~/Library/Application Support/pulse/`（`data.json`、备份和汇率缓存）。`-data <目录>` 可换一处。

卸载：从菜单栏退出，删掉 `Pulse.app`；不想保留数据再删上面的目录。通知权限的条目在“系统设置 → 通知”里。

Windows 上数据在 `%APPDATA%\pulse\`；从托盘菜单退出后删掉 `Pulse` 文件夹就卸载了，不想保留数据再删上面的目录。以上 Windows 说明没有在真机上验过。
