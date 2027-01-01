package look

import (
	_ "embed"
	"encoding/base64"
	"strings"

	"leek-desktop/internal/account"
)

var (
	//go:embed callback.html
	callbackPage string
	// resources/icon.png at 112 pixels.
	//go:embed icon.png
	callbackIcon []byte
)

// The way from the app to the service: there, broken, and not yet known.
const (
	lineThere  = `<path class="r" d="M0 20C30 2 60 38 120 20"/><circle class="ok" cx="60" cy="20.5" r="10"/><path class="tick" d="m55.5 20.5 3.2 3.3 6-6.6"/>`
	lineBroken = `<path class="r dash" d="M0 20C18 9 32 12 46 18M74 23C92 29 106 25 120 20"/><path class="x" d="m55 15.5 10 10m0-10-10 10"/>`
	lineOpen   = `<path class="r dash" d="M0 20C30 2 60 38 120 20"/>`
)

// CallbackPages are what the browser is left on after a sign-in. They are
// whole in themselves: nothing is fetched and nothing runs.
func (l Look) CallbackPages() account.Pages {
	if l.Veiled {
		return account.Pages{}
	}
	icon := base64.StdEncoding.EncodeToString(callbackIcon)
	page := func(line, title, heading, body, tip string) string {
		if tip != "" {
			tip = `<p class="tip">` + tip + `</p>`
		}
		return strings.NewReplacer("{{icon}}", icon, "{{line}}", line, "{{title}}", title,
			"{{heading}}", heading, "{{body}}", body, "{{tip}}", tip).Replace(callbackPage)
	}
	bar := "系统托盘里的"
	if Mac {
		bar = "菜单栏里的"
	}
	return account.Pages{
		SignedIn: page(lineThere, "已登录 "+AppName, "已登录 <em>"+AppName+"</em>",
			"这一页可以关掉了。", "没有自动切回时，请点"+bar+" "+AppName+" 图标。"),
		Canceled: page(lineBroken, "已取消登录", "已取消登录", "原有功能照常使用，这一页可以关掉了。", ""),
		Failed:   page(lineBroken, "没有完成登录", "没有完成登录", "请回到 "+AppName+"，重新点一次“登录”。", ""),
		Pending:  page(lineOpen, "请回到 "+AppName, "请回到 <em>"+AppName+"</em>", "登录结果会显示在“设置 → 账号”里。", ""),
	}
}
