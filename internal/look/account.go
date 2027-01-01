package look

import "leek-desktop/internal/account"

// Words of the account. Veiled there is no such thing, and each is empty.

func (l Look) AccountHeading() string { return l.pick("账号", "") }
func (l Look) AccountNote() string {
	return l.pick("登录可选。持仓、交易记录和复盘只留在本机。", "")
}
func (l Look) SignIn() string       { return l.pick("登录", "") }
func (l Look) SignOut() string      { return l.pick("退出登录", "") }
func (l Look) CancelSignIn() string { return l.pick("取消", "") }
func (l Look) RetryAccount() string { return l.pick("重试", "") }

// AccountReturned is the page the browser is left on. Whether the sign-in
// worked is not yet known there.
func (l Look) AccountReturned() string { return l.pick("请回到 "+AppName+" 查看结果", "") }

func (l Look) AccountReading() string { return l.pick("正在读取…", "") }
func (l Look) AccountWaiting() string { return l.pick("正在等浏览器", "") }

func (l Look) AccountState(s account.State) string {
	switch s {
	case account.SignedIn:
		return l.pick("已登录", "")
	case account.Unreadable:
		return l.pick("读不到本机的登录信息", "")
	case account.Uncleared:
		return l.pick("本机的登录信息没清掉", "")
	}
	return l.pick("未登录", "")
}

// AccountFailure is the line under the state, "" for none.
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
	}
	return ""
}
