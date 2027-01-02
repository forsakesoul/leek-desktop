package look

import "leek-desktop/internal/account"

// Words of the account. Veiled there is no such thing, and each is empty.

func (l Look) AccountHeading() string { return l.pick("账号", "") }

// AccountCard is what the settings say of the sign-in, and the one thing they
// offer to do about it.
type AccountCard struct {
	Title, Note, Button string // Note and Button are "" for none
	Primary             bool   // the button is the one to press
	SignedIn            bool
	Green               bool // both sides hold the same list
}

// AccountCard is the card of status. read is whether the store has been read,
// waiting whether the browser is waited for.
func (l Look) AccountCard(status account.Status, read, waiting bool) AccountCard {
	card := func(title, note, button string) AccountCard {
		return AccountCard{Title: l.pick(title, ""), Note: l.pick(note, ""), Button: l.pick(button, "")}
	}
	signIn := func(title, note, button string) AccountCard {
		c := card(title, note, button)
		c.Primary = true
		return c
	}
	switch {
	case waiting:
		return card("正在等浏览器", "请在浏览器里选择账号并确认", "取消")
	case !read:
		return card("正在读取…", "", "")
	case status.State == account.Uncleared:
		return card("本机的登录信息没清掉", "请再试一次", "重试")
	case status.State == account.Unreadable:
		keeper := "凭据管理器"
		if Mac {
			keeper = "系统钥匙串"
		}
		return card("读不到本机的登录信息", "请确认"+keeper+"可以使用", "重试")
	case status.State == account.SignedIn:
		note := "会自动保持，不用每次登录"
		if status.Failure == account.OtherAccount {
			note = signedInFailure(status.Failure)
		}
		c := card("已登录", note, "退出登录")
		c.SignedIn = !l.Veiled
		return c
	}
	switch status.Failure {
	case account.NotCompleted:
		return signIn("没有完成登录", "可能已取消或超时，可以再试一次", "登录")
	case account.Unreachable:
		return signIn("没连上账号服务器", "请检查网络，稍后再试", "登录")
	case account.NotSaved:
		return signIn("登录信息存不进本机", "没有登录，可以再试一次", "登录")
	case account.Expired:
		return signIn("登录已过期", "本机数据不受影响", "重新登录")
	case account.SignInAgain:
		return signIn("需要重新登录", "本机数据不受影响", "重新登录")
	case account.Unconfirmed:
		return signIn("本机已退出", "服务器没有确认，不影响本机使用", "登录")
	}
	return signIn("未登录", "可用 GitHub、Google 或 Apple 登录", "登录")
}

// AccountFailure names a failure for the log, "" for none.
func (l Look) AccountFailure(f account.Failure) string {
	switch f {
	case account.Unreachable:
		return l.pick("没连上账号服务器，稍后再试", "")
	case account.NotCompleted:
		return l.pick("没有完成登录", "")
	case account.NotSaved:
		return l.pick("登录信息存不进本机，没有登录", "")
	case account.Expired:
		return l.pick("登录已过期，请重新登录", "")
	case account.SignInAgain:
		return l.pick("需要重新登录", "")
	case account.Unconfirmed:
		return l.pick("本机已退出，服务器没有确认", "")
	case account.OtherAccount:
		return l.pick("登录的不是同一个账号，原来的登录没变", "")
	}
	return ""
}
