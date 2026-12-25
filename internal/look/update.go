package look

import (
	"strconv"

	"leek-desktop/internal/updates"
)

// Words of updating. Veiled, none has a link, an address or an error's text:
// each would say what the app is.

func (l Look) VersionLine(v string) string { return l.pick("版本 ", "Version ") + v }
func (l Look) CheckNow() string            { return l.pick("检查更新", "Check for updates") }
func (l Look) UpdateNow() string           { return l.pick("更新", "Update") }
func (l Look) RestartNow() string          { return l.pick("重启", "Restart") }
func (l Look) RetryNow() string            { return l.pick("重试", "Retry") }
func (l Look) AutoCheck() string {
	return l.pick("自动检查更新", "Check for updates automatically")
}
func (l Look) AutoCheckNote() string { return l.pick("每天一次", "Once a day") }
func (l Look) ReleaseNotes() string  { return l.pick("更新内容", "") }
func (l Look) DownloadPage() string  { return l.pick("打开下载页", "") }
func (l Look) FinishFirst() string {
	return l.pick("先处理完打开的对话框，再重启", "Finish the open dialog, then restart")
}

func (l Look) DoneFirst() string {
	return l.pick("先点完成或取消，再重启", "Choose Done or Cancel first, then restart")
}

// UpdateStatus is the small line under the version, "" for none. running is
// the version this is.
func (l Look) UpdateStatus(s updates.State, version, running string, percent int, windows bool) string {
	switch s {
	case updates.Checking:
		return l.pick("正在检查…", "Checking…")
	case updates.NoUpdate:
		return l.pick("暂时没有新版本", "No updates available")
	case updates.Available:
		return l.pick("有新版 "+version, version+" is available")
	case updates.Downloading:
		p := strconv.Itoa(percent) + "%"
		return l.pick("正在下载 "+p, "Downloading "+p)
	case updates.Ready:
		return l.pick(version+" 已装好，重启后生效", version+" is ready. Restart to finish")
	case updates.CheckFailed:
		return l.pick("没连上更新服务器，稍后再试", "Can't reach the update server")
	case updates.UpdateFailed:
		return l.pick("更新没成功，当前版本不受影响", "Update failed. Nothing was changed")
	case updates.Misplaced:
		if windows {
			return l.pick("先把 "+DiskName+" 文件夹解压到固定位置，再打开就能更新", "Extract the "+DiskName+" folder to a permanent location, then reopen to get updates")
		}
		return l.pick("退出后把 "+AppName+" 拖进“应用程序”，再打开就能更新", "Quit, move "+AppName+" to Applications, then reopen to get updates")
	case updates.NoAccess:
		if windows {
			return l.pick("这个文件夹不能写入，换到自己的用户文件夹里就能更新", "This folder is read-only. Move "+DiskName+" to your user folder to get updates")
		}
		return l.pick("当前账户不能更新，请手动下载新版", "This account can't install updates")
	case updates.Undone:
		return l.pick(version+" 启动失败，已退回 "+running, version+" failed to start. Restored "+running)
	}
	return ""
}

// UpdateLine is the line of the menu and the sidebar, "" for none.
func (l Look) UpdateLine(s updates.State, version string) string {
	switch s {
	case updates.Available:
		return l.pick("更新到 "+version, "Update to "+version)
	case updates.Downloading:
		return l.pick("正在下载更新…", "Downloading update…")
	case updates.Ready:
		return l.pick("重启以完成更新", "Restart to update")
	case updates.UpdateFailed:
		return l.pick("更新没成功，重试", "Update failed. Retry")
	case updates.Undone:
		return l.pick("更新已退回", "Update undone")
	}
	return ""
}
