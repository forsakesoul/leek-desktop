package look

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"leek-desktop/internal/store"
	"leek-desktop/internal/vscode"
)

// What is said of backups. Veiled they are of a config.

func (l Look) DataHeading() string  { return l.pick("数据", "Data") }
func (l Look) ExportBackup() string { return l.pick("导出备份…", "Back up config…") }
func (l Look) RestoreEntry() string { return l.pick("恢复备份…", "Restore config…") }
func (l Look) BackupWarning() string {
	return l.pick("备份里有自选、持仓和提醒，别发给别人；不含复盘", "Holds everything set up here. Keep the file private.")
}
func (l Look) RestoreTitle() string { return l.pick("恢复备份", "Restore config") }
func (l Look) RestoreNow() string   { return l.pick("恢复", "Restore") }

// when is a time of a backup, with its year unless it is this one.
func (l Look) when(at, now time.Time) string {
	at = at.Local()
	year := at.Year() != now.Local().Year()
	switch {
	case !l.Veiled && year:
		return at.Format("2006-01-02 15:04")
	case !l.Veiled:
		return at.Format("01-02 15:04")
	case year:
		return at.Format("Jan 2 2006, 15:04")
	}
	return at.Format("Jan 2, 15:04")
}

// SavedAt is the line under the title, none for a file that does not say.
func (l Look) SavedAt(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	return l.pick(l.when(at, now)+" 导出", "Saved "+l.when(at, now))
}

// Compared heads the columns of what there is and what there will be.
func (l Look) Compared() (now, after string) {
	return l.pick("现在", "Now"), l.pick("恢复后", "After")
}

// Counted names the rows of that table.
func (l Look) Counted() [4]string {
	if l.Veiled {
		return [4]string{"Services and jobs", "Job groups", "Capacity settings", "Alert rules"}
	}
	return [4]string{"自选", "基金分组", "持仓", "提醒"}
}

// Removed tells of what is listed now and not in the file: veiled only how
// many, else up to three by name. Nothing to tell is "".
func (l Look) Removed(names []string) string {
	n := len(names)
	switch {
	case n == 0:
		return ""
	case l.Veiled && n == 1:
		return "1 of yours is not in the file and will be removed."
	case l.Veiled:
		return strconv.Itoa(n) + " of yours are not in the file and will be removed."
	}
	text := strings.Join(names[:min(n, 3)], "、")
	if n > 3 {
		text += " 等 " + strconv.Itoa(n) + " 只"
	}
	return "备份里没有" + text + "，恢复后会移除。"
}

func (l Look) Replaced() string {
	return l.pick("现有的持仓和提醒会整体换成备份里的。", "Your capacity settings and alert rules are replaced too.")
}

func (l Look) Unchanged() string {
	return l.pick("主题、快捷键和伪装状态不变。", "Theme, shortcuts and view stay as they are.")
}

func (l Look) BadRules(n int) string {
	return l.pick("跳过（提醒无效或不在自选里）：", "Skipped (alert rules not usable): ") + strconv.Itoa(n)
}

// BackupError says why a file cannot be restored from.
func (l Look) BackupError(err error) string {
	switch {
	case errors.Is(err, vscode.ErrNotBackup):
		return l.pick("这不是 Probelet 的备份文件，现有数据没有改动。", "Not a config file. Nothing was changed.")
	case errors.Is(err, store.ErrNewer):
		return l.pick("备份来自更新的版本，请先更新 Probelet。", "From a newer version. Update first.")
	}
	return l.Error(err)
}

func (l Look) NotBackedUp(err error) string {
	return l.pick("备份没有导出："+err.Error(), "could not write that file")
}

// Restored is the line over the window after a restore, while it can be
// undone. at is zero for a file that does not say.
func (l Look) Restored(at, now time.Time) string {
	if l.Veiled {
		return "Config restored. Undo until the next edit."
	}
	what := "备份"
	if !at.IsZero() {
		what = " " + l.when(at, now) + " 的备份"
	}
	return "已恢复" + what + "，再改动自选、持仓或提醒就不能撤回"
}

func (l Look) Undo() string  { return l.pick("撤回", "Undo") }
func (l Look) GotIt() string { return l.pick("知道了", "OK") }
