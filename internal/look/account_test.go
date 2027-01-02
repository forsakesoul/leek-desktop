package look

import (
	"regexp"
	"strings"
	"testing"

	"leek-desktop/internal/account"
)

func TestTheAccountSaysNothingVeiled(t *testing.T) {
	l, plain := Look{Veiled: true}, Look{}
	words := func(l Look) []string {
		said := []string{l.AccountHeading()}
		add := func(c AccountCard) {
			said = append(said, c.Title)
			if c.Note != "" || l.Veiled {
				said = append(said, c.Note)
			}
			if c.Button != "" || l.Veiled {
				said = append(said, c.Button)
			}
		}
		add(l.AccountCard(account.Status{}, true, true))
		for s := account.SignedOut; s <= account.Uncleared; s++ {
			add(l.AccountCard(account.Status{State: s}, true, false))
		}
		for f := account.Unreachable; f <= account.OtherAccount; f++ {
			add(l.AccountCard(account.Status{Failure: f}, true, false))
			said = append(said, l.AccountFailure(f))
		}
		pages := l.CallbackPages()
		return append(said, pages.SignedIn, pages.Canceled, pages.Failed, pages.Pending, pages.Synced,
			pages.SyncCanceled, pages.SyncFailed)
	}
	for _, text := range words(l) {
		if text != "" {
			t.Errorf("veiled says %q", text)
		}
	}
	for i, text := range words(plain) {
		if text == "" {
			t.Error("nothing to say", i)
		}
		if strings.Contains(text, "Forsakesoul") {
			t.Error("names the service", i)
		}
	}
}

// A page is whole in itself: the browser fetches and runs nothing for it.
func TestTheCallbackPages(t *testing.T) {
	was := Mac
	t.Cleanup(func() { Mac = was })
	outside := regexp.MustCompile(`(?i)<script|<link|<iframe|<form|\son\w+=|https?:|url\(|@import|\{\{`)
	for _, mac := range []bool{true, false} {
		Mac = mac
		pages := Look{}.CallbackPages()
		bar := "系统托盘里的 Probelet 图标"
		if mac {
			bar = "菜单栏里的 Probelet 图标"
		}
		for name, x := range map[string]struct {
			page  string
			texts []string
		}{
			"in":            {pages.SignedIn, []string{"已登录 <em>Probelet</em>", "这一页可以关掉了。", "没有自动切回时，请点" + bar}},
			"canceled":      {pages.Canceled, []string{"已取消登录", "原有功能照常使用，这一页可以关掉了。"}},
			"failed":        {pages.Failed, []string{"没有完成登录", "请回到 Probelet，重新点一次“登录”。"}},
			"synced":        {pages.Synced, []string{"<title>已同意同步自选</title>", "已同意<em>同步自选</em>", "可以回到 Probelet 了", "没有自动切回时，请点" + bar}},
			"pending":       {pages.Pending, []string{"请回到 <em>Probelet</em>", "结果会显示在“设置 → 账号”里。"}},
			"sync canceled": {pages.SyncCanceled, []string{"<title>没有同意同步自选</title>", "自选没有上传，原有功能照常使用"}},
			"sync failed":   {pages.SyncFailed, []string{"<title>同意同步没有完成</title>", "自选没有上传，原有功能照常使用。", "请回到 Probelet 看一下结果"}},
		} {
			for _, text := range append(x.texts, `<img src="data:image/png;base64,iVBOR`, "prefers-color-scheme:dark") {
				if !strings.Contains(x.page, text) {
					t.Error(name, "lacks", text)
				}
			}
			if found := outside.FindString(x.page); found != "" {
				t.Error(name, "holds", found)
			}
			// Neither end of asking for the sync knows there was a sign-in, and
			// what is waited for may be either.
			for _, no := range []string{"原来的登录", "登录结果"} {
				if strings.Contains(x.page, no) {
					t.Error(name, "says", no)
				}
			}
			if strings.HasPrefix(name, "sync ") && strings.Contains(x.page, "登录") {
				t.Error(name, "speaks of signing in")
			}
			if strings.Contains(x.page, "正在切回") {
				t.Error(name, "claims to switch back")
			}
		}
	}
}
