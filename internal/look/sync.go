package look

import (
	"errors"
	"strconv"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/syncer"
	"leek-desktop/internal/watch"
)

// Words of the watchlist sync. Veiled there is no such thing: every function
// here answers with nothing at all.

// SyncRow is the switch that turns the sync on, and what it says under it.
type SyncRow struct {
	Title, Hint, Note string
	Button            string // what there is to look at, "" for nothing
	Shown, On         bool
	Disabled          bool // the switch does nothing as things are
}

// CloudRow is the account's copy, and the way to delete it.
type CloudRow struct {
	Title, Note, Button string
	Shown               bool
}

// Dialog is a question, or something to wait for.
type Dialog struct {
	Title       string
	Lines       []string
	SyncedTitle string
	Synced      []string // what goes to the account
	LocalTitle  string
	Local       []string // what stays here
	// Warn is said in bold after the lists, Rest goes on from it, and Footnote
	// is said last.
	Warn, Rest, Footnote string
	Cancel, OK           string // "" for no such button
	Danger               bool   // OK deletes
}

// Banner is a notice above the list.
type Banner struct {
	Title, Note string
	OK, Other   string // Other is "" for none
}

// EmptyEntry is the way in from a list with nothing in it.
type EmptyEntry struct{ Title, Note, Button string }

// ReviewEmpty is the page of reviews on a computer that has none.
type ReviewEmpty struct {
	Title, Note, Button         string
	Question, Explain, HowLabel string
	HowTitle                    string
	How                         []string
}

// syncProblem is how much a Why matters where the words are short.
type syncProblem int

const (
	passing syncProblem = iota // it goes by itself
	trouble                    // the user is to look
)

// syncWhy is why things stand as they do. Every Why has words.
func syncWhy(why syncer.Why, over syncer.Source, wait, now time.Time) (string, syncProblem) {
	switch why {
	case syncer.NoReason:
		return "", passing
	case syncer.Restored:
		return "这台电脑的数据换过了（恢复或导入）", trouble
	case syncer.SignedInAgain:
		return "重新登录过了，要再确认一次", trouble
	case syncer.Missing:
		return "云端没有自选了，也可能是同步服务暂时关闭", trouble
	case syncer.Uncertain:
		return "不确定上一次改动有没有传上去", trouble
	case syncer.Reopened:
		return "云端自选删掉后又重新保存过", trouble
	case syncer.Changed:
		return "云端自选和你刚才看到的不一样了", trouble
	case syncer.Unpermitted:
		return "需要重新同意同步，登录不受影响", trouble
	case syncer.Deleting:
		return "正在删除云端自选…", passing
	case syncer.Unsure:
		return "不确定云端删掉了没有。可以再点一次删除，或者重新开启同步", trouble
	case syncer.Damaged:
		return "这台电脑的同步记录坏了。打开开关，确认后重新开始", trouble
	case syncer.Unreadable:
		return "读不了这台电脑的同步记录。请检查数据文件夹能否读写，再重新打开应用", trouble
	case syncer.NewerState:
		return "同步记录来自更新版本的 " + AppName + "，更新应用后再用", trouble
	case syncer.NotSaved:
		return "同步记录存不进本机，暂时不同步。请检查磁盘空间和文件夹权限", trouble
	case syncer.RemoteNewer:
		return "账号里的自选来自更新版本，更新 " + AppName + " 后继续。两边都没有改动", trouble
	case syncer.RemoteInvalid:
		return "账号里的自选读不懂，两边都没有改动", trouble
	case syncer.RemoteTooBig:
		return "账号里的自选太大，这台电脑收不下，两边都没有改动", trouble
	case syncer.LocalInvalid:
		return "有分组名或代码无法同步，本机改动都还在", trouble
	case syncer.TooMany:
		return overWords(over) + "超过 " + strconv.Itoa(watch.MaxCodes) + " 只，本机改动都还在", trouble
	case syncer.TooManyGroups:
		return overWords(over) + "超过 " + strconv.Itoa(watch.MaxGroups) + " 组，本机改动都还在", trouble
	case syncer.NameTooLong:
		return overWords(over) + "有组名超过 " + strconv.Itoa(watch.MaxName) + " 个字，本机改动都还在", trouble
	case syncer.TooBig:
		return overWords(over) + "总大小超过 " + strconv.Itoa(watch.Limit>>10) + " KB，本机改动都还在", trouble
	case syncer.Rejected:
		return "服务器没有接收这次改动，本机改动都还在", trouble
	case syncer.OverLimit:
		return "超过了服务器的上限（" + strconv.Itoa(watch.MaxCodes) + " 只、" +
			strconv.Itoa(watch.MaxGroups) + " 组、组名 " + strconv.Itoa(watch.MaxName) + " 个字、总大小 " +
			strconv.Itoa(watch.Limit>>10) + " KB），本机改动都还在", trouble
	case syncer.Failed:
		return "没有同步成功，稍后自动再试", passing
	case syncer.Limited:
		return "请求太频繁，" + until(wait, now), passing
	case syncer.Refused:
		return "服务器暂时不让同步，" + until(wait, now), trouble
	}
	return "", passing
}

// overWords says whose lists hold too much.
func overWords(over syncer.Source) string {
	switch over {
	case syncer.OverHere:
		return "这台电脑的自选"
	case syncer.OverTogether:
		return "两边合起来的自选"
	case syncer.OverAccount:
		return "账号里的自选"
	}
	return "自选"
}

// until says when to expect the next try.
func until(wait, now time.Time) string {
	if !wait.After(now) {
		return "稍后再试"
	}
	// Rounded up: at the minute named, it is to be over.
	at := wait.Add(time.Minute - time.Nanosecond).Truncate(time.Minute).In(now.Location())
	if at.YearDay() == now.YearDay() && at.Year() == now.Year() {
		return "等到 " + at.Format("15:04") + " 再继续"
	}
	return "等到 " + at.Format("1月2日 15:04") + " 再继续"
}

// syncFailed is why the last thing asked for was not done.
func syncFailed(why syncer.Why, wait, now time.Time) string {
	switch why {
	case syncer.NoReason:
		return ""
	case syncer.Uncertain:
		return "还没删除：刚才的上传还没核实，可能仍会完成。核实后请再点一次删除；不想继续上传，可以先关闭同步"
	case syncer.Failed:
		return "没有成功，请稍后再试"
	case syncer.Rejected:
		return "服务器没有接受这次操作"
	case syncer.Missing:
		return "云端没有自选，也可能是同步服务暂时关闭"
	case syncer.Unpermitted:
		return "需要重新同意同步，登录不受影响"
	}
	text, _ := syncWhy(why, "", wait, now)
	return text
}

// ago says how long since t.
func ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " 分钟前"
	}
	t = t.In(now.Location())
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return "今天 " + t.Format("15:04")
	}
	return t.Format("1月2日")
}

// syncLine is the one line on how the sync stands, for a signed-in user.
func syncLine(status account.Status, s syncer.Status, now time.Time) string {
	// A deletion of unknown outcome says more than that the last thing failed.
	if s.Failed != syncer.NoReason && s.Why != syncer.Unsure {
		return syncFailed(s.Failed, s.Wait, now)
	}
	// Without leave nothing is sent, whatever the state file says.
	if !status.Sync && (s.Mode == syncer.On || s.Mode == syncer.Confirm) {
		text, _ := syncWhy(syncer.Unpermitted, "", s.Wait, now)
		return text
	}
	if s.Ask != nil {
		return "有一批删除等你确认"
	}
	why, _ := syncWhy(s.Why, s.Over, s.Wait, now)
	if why != "" {
		if s.Mode == syncer.Confirm && s.Why != syncer.Unpermitted && s.Why != syncer.Damaged {
			return why + "。同步已暂停，打开开关重新确认"
		}
		return why
	}
	switch s.Mode {
	case syncer.Unasked, syncer.Declined:
		return "这台电脑还没开启同步"
	case syncer.Off:
		return "这台电脑不再同步"
	case syncer.Deleted:
		return "云端自选已删除，同步已停止"
	case syncer.Confirm:
		return "同步已暂停，打开开关重新确认"
	case syncer.On:
		switch {
		case s.Working:
			return "正在同步自选…"
		case s.Unsent:
			return "有改动待同步，联网后自动补上"
		case s.Aligned.IsZero():
			return "同步已开启"
		}
		return strconv.Itoa(s.Count) + " 只自选已同步，" + ago(s.Aligned, now)
	}
	return ""
}

// broken is a state file that does not let the sync be turned on or off.
func broken(why syncer.Why) bool { return why == syncer.Unreadable || why == syncer.NewerState }

// SyncShort is the sidebar's word beside the settings, "" for none.
func (l Look) SyncShort(status account.Status, s syncer.Status) string {
	if l.Veiled || status.State != account.SignedIn {
		return ""
	}
	_, problem := syncWhy(s.Why, s.Over, s.Wait, time.Time{})
	switch {
	case s.Why == syncer.Damaged || s.Why == syncer.NotSaved || broken(s.Why):
		return "有问题"
	// Waiting on the user's yes, which is no fault.
	case s.Ask != nil, s.Mode == syncer.Confirm, s.Mode == syncer.On && !status.Sync:
		return "待确认"
	case s.Why == syncer.Unsure:
		return "有问题"
	case s.Mode != syncer.On:
		return ""
	// Before what waits to be sent: in trouble it does not go by itself.
	case problem == trouble:
		return "有问题"
	case s.Unsent, s.Why == syncer.Failed, s.Why == syncer.Limited:
		return "待同步"
	case s.Aligned.IsZero():
		return "" // never yet the same
	}
	return "已同步"
}

// SyncRow is the switch in the settings. It is there only for the signed in.
func (l Look) SyncRow(status account.Status, s syncer.Status, now time.Time) SyncRow {
	if l.Veiled || status.State != account.SignedIn {
		return SyncRow{}
	}
	r := SyncRow{Title: "同步自选", Hint: "含置顶、基金分组和排序方式", Note: syncLine(status, s, now),
		Shown: true, On: s.Mode == syncer.On, Disabled: broken(s.Why) || s.Why == syncer.Deleting}
	if s.Ask != nil {
		r.Button = "查看"
	}
	return r
}

// CloudRow is there while this computer can ask for the account's copy to be
// deleted.
func (l Look) CloudRow(status account.Status, s syncer.Status, now time.Time) CloudRow {
	if l.Veiled || status.State != account.SignedIn || !status.Sync || broken(s.Why) || s.Why == syncer.Damaged {
		return CloudRow{}
	}
	switch s.Mode {
	case syncer.On, syncer.Confirm, syncer.Off:
	default:
		return CloudRow{}
	}
	r := CloudRow{Title: "云端自选", Note: "服务器上保存的那一份", Button: "删除…", Shown: true}
	if s.Mode == syncer.On && !s.Aligned.IsZero() {
		r.Note = "上次同步：" + ago(s.Aligned, now)
	}
	return r
}

// SyncCard is AccountCard with what the sync has to say. The sign-in comes
// first: of the signed out nothing is said to be syncing or waiting. asked is
// that the failure in status is of the leave the user has just asked for: one
// of a renewal in the background is not told to the signed in.
func (l Look) SyncCard(status account.Status, read, waiting, asked bool, s syncer.Status, now time.Time) AccountCard {
	if l.Veiled {
		return AccountCard{}
	}
	c := l.AccountCard(status, read, waiting)
	if waiting || !read {
		return c
	}
	switch status.State {
	case account.SignedOut:
		switch {
		case status.Failure == account.NoFailure:
			c.Note = "登录后，换电脑也能取回自选"
		case status.Failure == account.Expired && s.Mode == syncer.On:
			c.Note = "同步已暂停，自选都还在本机"
		}
	case account.SignedIn:
		if failure := signedInFailure(status.Failure); asked && failure != "" {
			c.Note = failure
			break
		}
		c.Note = syncLine(status, s, now)
		c.Green = l.SyncShort(status, s) == "已同步" && !s.Working && s.Failed == syncer.NoReason
	}
	return c
}

// signedInFailure is a failure to get leave for the sync, which leaves the
// sign-in as it was.
func signedInFailure(f account.Failure) string {
	switch f {
	case account.OtherAccount:
		return "选的不是现在登录的账号，原来的登录没变"
	case account.NotCompleted:
		return "没有完成同意，原来的登录没变"
	case account.Unreachable:
		return "没连上账号服务器，原来的登录没变"
	case account.NotSaved:
		return "登录信息存不进本机，原来的登录没变"
	}
	return ""
}

// SyncFootnote is what stands under the account in the settings.
func (l Look) SyncFootnote(signedIn bool) string {
	if signedIn {
		return l.pick("复盘笔记不会同步，持仓、交易记录和提醒也只留在本机。", "")
	}
	return l.pick("可用 GitHub、Google 或 Apple 登录。不登录也能用现有功能。复盘笔记不会同步。", "")
}

const (
	reviewsStay = "复盘笔记不会同步。"
	copyReviews = "换电脑时，要自己复制复盘文件夹。"
	keptWhere   = "自选会保存在 Forsakesoul 的账号服务器上，随时可以关闭或删除。"
)

// asking is a dialog that says what is synced and what is not.
func asking(title, ok string, lines ...string) Dialog {
	return Dialog{Title: title, Lines: lines, Warn: reviewsStay, Rest: copyReviews, Footnote: keptWhere,
		SyncedTitle: "会同步", Synced: []string{"自选和置顶", "基金分组", "排序方式"},
		LocalTitle: "只留在本机", Local: []string{"复盘笔记", "持仓、成本、交易记录", "提醒和主题"},
		Cancel: "先不同步", OK: ok}
}

const mayReturn = "这次是重新开始：之前删掉的自选可能会回来。"

// EnableDialog is what is said before the sync is first turned on; here is how
// many are listed on this computer, and untouched that the lists are still
// those of a new install.
func (l Look) EnableDialog(here int, untouched bool) Dialog {
	if l.Veiled {
		return Dialog{}
	}
	line := "这台电脑的 " + strconv.Itoa(here) + " 只自选会保存到你的账号，换电脑登录就能取回。"
	// A new install's lists are not sent where the account has none.
	if untouched {
		line = "开启后，在这台电脑上改过的自选会保存到你的账号。"
	}
	return asking("在你的电脑之间同步自选？", "开启同步", line)
}

// Asking is what the app knows of how a preview was come to.
type Asking struct {
	Restarted bool // the sync was on before
	Untouched bool // the lists here are still those of a new install
	Fetching  bool // the user asked for the account's list
}

// PreviewDialog is the question a preview calls for. Where the account never
// had a list there is none to ask, unless one was to be fetched from it.
func (l Look) PreviewDialog(p syncer.Preview, a Asking) Dialog {
	if l.Veiled {
		return Dialog{}
	}
	var d Dialog
	switch p.Cloud {
	case syncer.Never:
		if !a.Fetching {
			return Dialog{}
		}
		d = l.EnableDialog(p.Here, a.Untouched)
		d.Lines = append([]string{"账号里还没有自选。"}, d.Lines...)
		return d
	case syncer.Present:
		there := strconv.Itoa(p.There)
		if a.Untouched {
			return asking("使用账号里的自选？", "开启同步",
				"这台电脑现在是刚装好时的默认自选，会换成账号里的 "+there+" 只。")
		}
		d = asking("合并两边的自选？", "合并并同步",
			"这台电脑有 "+strconv.Itoa(p.Here)+" 只，账号里有 "+there+" 只，合并后共 "+
				strconv.Itoa(p.AfterTogether)+" 只，不会丢掉任何一只。")
	case syncer.Gone:
		d = asking("重新保存到账号？", "重新保存",
			"账号里的自选之前删除过。要把这台电脑的 "+strconv.Itoa(p.Here)+" 只自选重新保存上去吗？")
	default:
		return Dialog{}
	}
	if a.Restarted {
		d.Lines = append([]string{d.Lines[0], mayReturn}, d.Lines[1:]...)
	}
	return d
}

// DeleteDialog is the deletion of the account's copy at each stage. again is
// that it was confirmed, and the copy had changed by then.
func (l Look) DeleteDialog(a syncer.DeleteAsk, again bool, wait, now time.Time) Dialog {
	if l.Veiled {
		return Dialog{}
	}
	d := Dialog{Title: "删除云端自选？"}
	if a.Cancel {
		d.Cancel = "取消"
	}
	switch a.Stage {
	case syncer.DeleteQueued:
		line := "等着读取云端自选，可能要等一会儿。"
		if wait.After(now) {
			line = "现在还不能读取云端自选，" + until(wait, now) + "。"
		}
		d.Lines = []string{line}
	case syncer.DeleteReading:
		d.Lines = []string{"正在读取云端自选…"}
	case syncer.DeleteShown:
		switch a.Cloud {
		case syncer.Present:
			d.Lines = []string{"服务器上的 " + strconv.Itoa(a.Codes) +
				" 只自选会被删除，所有电脑停止同步。每台电脑上已有的自选都会保留。"}
			d.OK, d.Danger = "删除云端自选", true
		case syncer.Never:
			d.Lines, d.Cancel = []string{"账号里没有保存自选，没有可删的。"}, "关闭"
		case syncer.Gone:
			d.Lines, d.Cancel = []string{"账号里的自选已经删掉了。"}, "关闭"
		}
	case syncer.DeleteSent:
		d.Title, d.Lines = "正在删除…", []string{"已经发出删除请求，不能取消。"}
	}
	if again {
		d.Lines = append([]string{"云端刚有变化，还没有删除。现在同步是关的。"}, d.Lines...)
	}
	return d
}

// AskDialog is a deletion too large to be made without asking.
func (l Look) AskDialog(a syncer.Ask) Dialog {
	if l.Veiled {
		return Dialog{}
	}
	d := Dialog{Title: "要删掉这么多自选吗？", Cancel: "关闭同步", OK: "确认删除", Danger: true}
	if n := len(a.FromAccount); n > 0 {
		d.Lines = append(d.Lines, "这台电脑删掉了 "+strconv.Itoa(n)+" 只。确认后，账号和其他电脑里也会删掉。")
	}
	if n := len(a.FromHere); n > 0 {
		d.Lines = append(d.Lines, "别处删掉了 "+strconv.Itoa(n)+" 只。确认后，这台电脑上也会删掉。")
	}
	return d
}

// ConsentDialog stands while the browser is waited for, signed in or not.
func (l Look) ConsentDialog(signedIn bool) Dialog {
	if l.Veiled {
		return Dialog{}
	}
	line := "请在浏览器里选择账号并确认，同意同步自选。"
	if signedIn {
		line = "请在浏览器里选现在登录的账号并确认。"
	}
	return Dialog{Title: "在浏览器里同意同步", Lines: []string{line}, Cancel: "取消"}
}

// PreviewLost is said where a preview came to nothing and gave no reason.
func (l Look) PreviewLost() string { return l.pick("没有读到云端自选，请再试一次", "") }

// EnableError is why the yes to turning the sync on was not carried out, ""
// for no error or one the engine does not give.
func (l Look) EnableError(err error) string {
	switch {
	case errors.Is(err, syncer.ErrNotSaved):
		return l.pick("没能存进本机，所以同步没有开启。请检查磁盘空间和文件夹权限", "")
	case errors.Is(err, syncer.ErrSignInAgain):
		return l.pick("需要重新登录后再开启同步", "")
	case errors.Is(err, syncer.ErrNotNow):
		return l.pick("现在还不能操作，请稍后再试", "")
	}
	return ""
}

// SyncError is why something else asked of the sync was not done.
func (l Look) SyncError(err error) string {
	if errors.Is(err, syncer.ErrNotSaved) {
		return l.pick("没能存进本机。请检查磁盘空间和文件夹权限", "")
	}
	return l.pick("现在还不能操作，请稍后再试", "")
}

// DeleteFailed is why the yes to deleting the account's copy was not sent.
func (l Look) DeleteFailed(err error) string {
	if errors.Is(err, syncer.ErrNotSaved) {
		return l.pick("没能存进本机，所以还没有删除。请检查磁盘空间和文件夹权限，再点一次", "")
	}
	return l.SyncError(err)
}

// Withdrawn is said where what was agreed to was for another account, or for
// data since replaced.
func (l Look) Withdrawn() string {
	return l.pick("账号或这台电脑的数据换过了，刚才的操作已停下", "")
}

// ConsentButton asks for the leave to sync that the sign-in lacks.
func (l Look) ConsentButton() string { return l.pick("重新同意", "") }

// FetchedBanner says how many came from the account to an empty computer.
func (l Look) FetchedBanner(n int) Banner {
	if l.Veiled {
		return Banner{}
	}
	title := "已取回 " + strconv.Itoa(n) + " 只自选"
	// Only groups came, with no fund in any.
	if n == 0 {
		title = "已取回基金分组，里面还没有基金"
	}
	return Banner{Title: title, Note: "复盘笔记不会同步，要从原来的电脑复制", OK: "知道了"}
}

// KeptBanner is of the codes deleted elsewhere and held here, by their names.
func (l Look) KeptBanner(names []string) Banner {
	if l.Veiled || len(names) == 0 {
		return Banner{}
	}
	who, it := names[0], "它"
	if len(names) > 1 {
		who, it = names[0]+"等 "+strconv.Itoa(len(names))+" 只", "它们"
	}
	return Banner{Title: who + "已在另一台电脑删除",
		Note: "这台电脑记着" + it + "的持仓或提醒，所以先留着", OK: "留着", Other: "也删掉"}
}

// ResumeSync is the menu entry of a code kept here alone.
func (l Look) ResumeSync() string { return l.pick("重新同步", "") }

// EmptyEntry is what an empty list offers to a user of another computer, who
// may or may not be signed in.
func (l Look) EmptyEntry(signedIn bool) EmptyEntry {
	if l.Veiled {
		return EmptyEntry{}
	}
	e := EmptyEntry{Title: "在别的电脑用过 " + AppName + "？",
		Note: "登录后取回自选、置顶和基金分组。复盘笔记不会同步。", Button: "登录，取回自选"}
	if signedIn {
		e.Note, e.Button = "可以取回账号里的自选、置顶和基金分组。复盘笔记不会同步。", "取回自选"
	}
	return e
}

// ReadingDialog stands while the account's list is read.
func (l Look) ReadingDialog() Dialog {
	if l.Veiled {
		return Dialog{}
	}
	return Dialog{Title: "正在读取云端自选…", Cancel: "取消"}
}

// DeleteEnded is the dialog of a deletion that is over and did not delete.
func (l Look) DeleteEnded(status account.Status, s syncer.Status, now time.Time) Dialog {
	if l.Veiled {
		return Dialog{}
	}
	line := "还没有删除，可以再试一次。"
	// Only a reason: how the sync stands otherwise says nothing of this.
	if s.Failed != syncer.NoReason || s.Why != syncer.NoReason {
		line = syncLine(status, s, now)
	}
	return Dialog{Title: "删除云端自选？", Lines: []string{line}, Cancel: "关闭"}
}

// Underway is said after the sync is turned off with a change on its way.
func (l Look) Underway() string {
	return l.pick("同步已关闭。刚发出的改动可能仍会完成。", "")
}

// DisableUnsaved is said where turning the sync off did not reach the disk.
func (l Look) DisableUnsaved() string {
	return l.pick("没能存进本机，重启应用后同步可能仍是开着的。请检查磁盘空间和文件夹权限", "")
}

// VerifyButton asks whether a deletion of unknown outcome was made.
func (l Look) VerifyButton() string { return l.pick("核实", "") }

// AskRemoveKept is the question before several codes deleted elsewhere go
// here as well.
func (l Look) AskRemoveKept(n int) string {
	return l.pick("把这 "+strconv.Itoa(n)+" 只在这台电脑上也删掉？它们的持仓和提醒会一起删除。", "")
}

// ReviewEmpty says why there is no review here and how to bring them over to
// dir, the folder of reviews on this computer.
func (l Look) ReviewEmpty(dir string) ReviewEmpty {
	if l.Veiled {
		return ReviewEmpty{}
	}
	show := l.Reveal()
	return ReviewEmpty{
		Title: "这台电脑还没有复盘", Note: "点“写复盘”，从今天开始", Button: "写复盘",
		Question: "在别的电脑写过？",
		Explain:  "复盘笔记不会同步，只存在写它的那台电脑上。把那边的复盘文件夹复制过来就能看到。",
		HowLabel: "查看复制方法", HowTitle: "把复盘搬过来",
		How: []string{
			"在原来的电脑上打开一篇复盘，点“" + show + "”找到复盘文件夹。",
			"把整个文件夹里的文件复制到这台电脑的复盘文件夹：" + dir,
		},
	}
}

// ReviewNotice is the body of the notice before the first review, where there
// is an account to sync with.
func (l Look) ReviewNotice() []string {
	if l.Veiled {
		return nil
	}
	return []string{
		"复盘笔记不会同步。登录并开启自选同步后也一样，" + AppName + " 不会上传复盘。",
		"文件是没有加密的 Markdown，会用你的默认应用打开。",
	}
}
