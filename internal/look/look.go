// Package look turns quotes and errors into every word and color role the
// app shows. Veiled, it reads as a service monitor and gives no sign of
// markets. Nothing else in the app spells out text or reads a Quote to show
// it: another disguise is a change here only.
package look

import (
	"errors"
	"hash/fnv"
	"math"
	"runtime"
	"strconv"
	"strings"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
	"leek-desktop/internal/vscode"
)

// AppName gives nothing away in either look.
const AppName = "Probelet"

// DiskName is what the app was first called. The files of the app keep it:
// an update puts the new version where the old one was.
const DiskName = "Pulse"

// Tone is the color role of a value or a line.
type Tone int

const (
	Plain Tone = iota
	Up
	Down
	Accent // the neutral blue
)

type Look struct{ Veiled bool }

func (l Look) pick(plain, veiled string) string {
	if l.Veiled {
		return veiled
	}
	return plain
}

// Words is every fixed string.
type Words struct {
	All, Stocks, Funds, NewGroup, Settings, Dashboard, Quit, Search, Empty, NoneYet string
	Name, Trend, Price, Change, NoSeries, Chart                                     string
	Open, High, Low, Prev, Nav                                                      string
	Pin, Pinned, Rename, Remove, MoveUp, MoveDown, DeleteGroup                      string
	Cancel, Confirm, Save, Close, Done                                              string
	Alias, AliasHint, GroupName, Sidebar, List, Detail, Categories                  string
	Appearance, Veiled, Real, Protect, HideKey, LookKey                             string
	ToggleLook, HideAll, OpenPanel, NotFound                                        string
	Holding, Quantity, Cost, Worth, Today, TotalGain                                string
	AddHolding, EditHolding, ClearHolding                                           string
	// The settings and the floating panel.
	LookSection, View, ColorMode, Auto, Light, Dark, Theme     string
	Floating, KeepOnTop, KeepOnTopNote, Unpin                  string
	Opacity, OpacityNote, Shortcuts, ShowKey, General, AtLogin string
	Themes                                                     [4]string // in the order offered
	// Choosing what the panels show.
	Choose, ShowAll, PanelNote, ShowInPanel, InPanel string
	MenuBar, QuietClosed                             string
	PrevCode, NextCode, StepKeys                     string
	ExportLogs                                       string
	Back, HideList, ShowList, ChartRow               string
	// Of a coin, plain only.
	Dollar, SinceEight, AtEight, TapToAdd string
	// Of a rise and a fall, plain only.
	Tones     string
	ToneNames [3]string
}

var plainWords = Words{
	All: "全部", Stocks: "市场", Funds: "基金", NewGroup: "新建分组", Settings: "设置", Dashboard: "打开主窗口", Quit: "退出",
	Search: "搜索代码或名称", Empty: "列表为空", NoneYet: "还没有自选，在右上角搜索添加",
	Name: "名称", Trend: "分时", Price: "最新价", Change: "涨跌幅", NoSeries: "暂无分时数据", Chart: "分时走势",
	Open: "今开", High: "最高", Low: "最低", Prev: "昨收", Nav: "单位净值",
	Pin: "放菜单栏", Pinned: "已在菜单栏", Rename: "改别名", Remove: "删除", MoveUp: "上移", MoveDown: "下移", DeleteGroup: "删除分组",
	Cancel: "取消", Confirm: "确认删除", Save: "保存", Close: "关闭", Done: "完成",
	Alias: "别名", AliasHint: "伪装时显示，只能用字母和数字", GroupName: "分组名", Sidebar: "分类", List: "行情列表", Detail: "详情", Categories: "行情",
	Appearance: "外观", Veiled: "伪装", Real: "看盘", Protect: "尽量不出现在截屏里", HideKey: "全部隐藏", LookKey: "切换伪装 / 看盘",
	ToggleLook: "切换伪装 / 看盘", HideAll: "全部隐藏", OpenPanel: "打开面板", NotFound: "没有找到支持的代码",
	Holding: "持仓", Quantity: "数量", Cost: "成本价", Worth: "市值", Today: "今日盈亏", TotalGain: "累计盈亏",
	AddHolding: "录入持仓", EditHolding: "编辑持仓", ClearHolding: "清除持仓",
	LookSection: "外观", View: "显示", ColorMode: "深浅", Auto: "跟随系统", Light: "浅色", Dark: "深色", Theme: "主题",
	Floating: "浮窗", KeepOnTop: "固定在最前面", KeepOnTopNote: "切换桌面和全屏时也在", Unpin: "取消固定",
	Opacity: "不透明度", OpacityNote: "鼠标停上去会恢复清晰", Shortcuts: "快捷键", ShowKey: "显示 / 收起浮窗", General: "通用", AtLogin: "开机自动启动",
	Themes: [4]string{"蓝灰", "石墨", "纸墨", "终端"},
	Choose: "挑选", ShowAll: "全部显示", PanelNote: "浮窗也只显示这几只", ShowInPanel: "在浮窗里显示", InPanel: "浮窗里有",
	MenuBar: "菜单栏", QuietClosed: "休市时只留图标",
	PrevCode: "上一只", NextCode: "下一只", StepKeys: "上一只 / 下一只",
	ExportLogs: "导出日志",
	Back:       "返回", HideList: "收起列表", ShowList: "展开列表", ChartRow: "走势图",
	Dollar: "美元", SinceEight: "较 8 点", AtEight: "8 点价", TapToAdd: "点一下添加",
	Tones: "涨跌色", ToneNames: [3]string{"红涨绿跌", "绿涨红跌", "不上色"},
}

var veiledWords = Words{
	All: "All services", Stocks: "Clusters", Funds: "Jobs", NewGroup: "New job group", Settings: "Settings", Dashboard: "Dashboard", Quit: "Quit",
	Search: "Add service…", Empty: "No services", NoneYet: "No services yet. Add one from the search at the top right.",
	Name: "Service", Trend: "Trend", Price: "Latency", Change: "Change", NoSeries: "No samples", Chart: "Latency",
	Open: "Start", High: "Peak", Low: "Floor", Prev: "Baseline", Nav: "Committed",
	Pin: "Pin to menu bar", Pinned: "Pinned", Rename: "Rename", Remove: "Remove", MoveUp: "Move up", MoveDown: "Move down", DeleteGroup: "Delete group",
	Cancel: "Cancel", Confirm: "Confirm", Save: "Save", Close: "Close", Done: "Done",
	Alias: "Alias", AliasHint: "Letters and digits", GroupName: "Group name", Sidebar: "Views", List: "Services", Detail: "Details", Categories: "Status",
	Appearance: "Appearance", Veiled: "Quiet", Real: "Detail", Protect: "Try to stay out of captures", HideKey: "Hide all", LookKey: "Switch view",
	ToggleLook: "Switch view", HideAll: "Hide all", OpenPanel: "Open panel", NotFound: "No such service",
	Holding: "Capacity", Quantity: "Units", Cost: "Base", Worth: "Load", Today: "Δ 24h", TotalGain: "Δ all",
	AddHolding: "Set capacity", EditHolding: "Edit capacity", ClearHolding: "Clear capacity",
	LookSection: "Appearance", View: "View", ColorMode: "Color mode", Auto: "Auto", Light: "Light", Dark: "Dark", Theme: "Theme",
	Floating: "Floating panel", KeepOnTop: "Keep on top", KeepOnTopNote: "Also over full-screen apps", Unpin: "Unpin",
	Opacity: "Opacity", OpacityNote: "Solid under the pointer", Shortcuts: "Shortcuts", ShowKey: "Show or hide panel", General: "General", AtLogin: "Open at login",
	Themes: [4]string{"Slate", "Graphite", "Paper", "Console"},
	Choose: "Choose", ShowAll: "Show all", PanelNote: "Also in the floating panel", ShowInPanel: "Show in panel", InPanel: "In panel",
	MenuBar: "Menu bar", QuietClosed: "Icon only when idle",
	PrevCode: "Previous service", NextCode: "Next service", StepKeys: "Previous / next",
	ExportLogs: "Export logs",
	Back:       "Back", HideList: "Hide list", ShowList: "Show list", ChartRow: "Chart",
}

// Mac is whether this is macOS, which names some things differently.
var Mac = runtime.GOOS == "darwin"

func (l Look) Words() Words {
	w := plainWords
	if l.Veiled {
		w = veiledWords
	}
	if !Mac {
		w.Pin, w.Pinned = l.pick("放托盘", "Pin to tray"), l.pick("已在托盘", "Pinned")
		// Windows has no way to put a window on every desktop.
		w.KeepOnTopNote = l.pick("盖在其他窗口上面", "Above other windows")
	}
	return w
}

// Markets are the views of one kind of stock or coin, in the order shown.
var Markets = []string{"a", "hk", "us", "futures", "crypto"}

// Market is which of Markets code belongs to, "" for a fund.
func Market(code string) string {
	switch {
	case strings.HasPrefix(code, "sh"), strings.HasPrefix(code, "sz"), strings.HasPrefix(code, "bj"):
		return "a"
	case strings.HasPrefix(code, "hk"):
		return "hk"
	case strings.HasPrefix(code, "usr_"):
		return "us"
	case strings.HasPrefix(code, "nf_"), strings.HasPrefix(code, "hf_"):
		return "futures"
	case strings.HasPrefix(code, "cc_"):
		return "crypto"
	}
	return ""
}

func (l Look) MarketName(market string) string {
	switch market {
	case "a":
		return l.pick("A 股", "core")
	case "hk":
		return l.pick("港股", "edge")
	case "us":
		return l.pick("美股", "us")
	case "futures":
		return l.pick("期货", "queue")
	case "crypto":
		return l.pick("加密货币", "mesh")
	}
	return ""
}

// Group is what the i-th fund group is called.
func (l Look) Group(i int, name string) string {
	return l.pick(name, "batch-"+strconv.Itoa(i+1))
}

// prefix begins every veiled name of a market, "" for funds.
func prefix(market string) string {
	switch market {
	case "a":
		return "core/"
	case "hk":
		return "edge/"
	case "us":
		return "us/"
	case "futures":
		return "queue/"
	case "crypto":
		return "mesh/"
	}
	return "batch/"
}

// The words that stand in for codes, none over 6 letters: the name column of
// the small panel holds no more. Their number and order are fixed for good: a
// name is found from a hash of the code into these lists, so a change would
// rename what is waiting for its name to be written.
var (
	services = strings.Fields("auth cache config search login upload mailer notify router health feeds flags " +
		"locale media avatar audit tokens proxy events render assets webapp stream worker")
	jobs = strings.Fields("backup rotate export import purge dedupe mirror sync geoip vacuum warmup retry " +
		"digest clean thumbs expire")
)

// words are those for code, and where among them it starts.
func words(code string) ([]string, int) {
	list := services
	if Market(code) == "" {
		list = jobs
	}
	h := fnv.New32a()
	h.Write([]byte(code))
	return list, int(h.Sum32() % uint32(len(list)))
}

// taken is the names that others under the prefix of code have, listed still
// or not.
func taken(code string, aliases map[string]string) map[string]bool {
	out := map[string]bool{}
	for other, name := range aliases {
		if other != code && prefix(Market(other)) == prefix(Market(code)) {
			out[strings.ToLower(name)] = true
		}
	}
	return out
}

// PickAlias is the word to store for a code that has no abbreviation.
func PickAlias(code string, aliases map[string]string) string {
	used := taken(code, aliases)
	list, start := words(code)
	for n := 1; ; n++ {
		for k := range list {
			name := list[(start+k)%len(list)]
			if n > 1 {
				name += "-" + strconv.Itoa(n)
			}
			if !used[name] {
				return name
			}
		}
	}
}

// Unique is abbr, numbered if another code under the same prefix has it.
func Unique(code, abbr string, aliases map[string]string) string {
	used := taken(code, aliases)
	name := strings.ToLower(abbr)
	for n := 2; used[name]; n++ {
		name = strings.ToLower(abbr) + "-" + strconv.Itoa(n)
	}
	return name
}

// Alias is what code is called while veiled. stored is the name the data file
// holds for it; until there is one, the word the code starts at.
func Alias(code, stored string) string {
	if stored == "" {
		list, start := words(code)
		stored = list[start]
	}
	return prefix(Market(code)) + strings.ToLower(stored)
}

// found is the name of a search result, which has to tell which code was
// typed: the abbreviation, or else the code.
func found(code, abbr string) string {
	if abbr != "" {
		return Alias(code, abbr)
	}
	switch Market(code) {
	case "crypto":
		// Left empty: the code would say which coin.
	case "a", "hk":
		abbr = code[2:]
	case "us":
		abbr = code[4:]
	case "futures":
		abbr = code[3:]
	default:
		abbr = code
	}
	return Alias(code, abbr)
}

// Title is the name of a quote: its own, or its alias.
func (l Look) Title(q quote.Quote, alias string) string {
	if l.Veiled {
		return Alias(q.Code, alias)
	}
	return q.Name
}

// number writes v with thousands separators and a true minus sign.
func number(v float64, decimals int) string {
	s := strconv.FormatFloat(math.Abs(v), 'f', decimals, 64)
	whole, frac, dot := strings.Cut(s, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if dot {
		whole += "." + frac
	}
	if v < 0 && strings.Trim(s, "0.") != "" {
		return "−" + whole
	}
	return whole
}

func signed(v float64, decimals int) string {
	s := number(v, decimals)
	if v > 0 && strings.Trim(s, "0.,") != "" {
		return "+" + s
	}
	return s
}

// Value is a price or another amount in the units of q.
func (l Look) Value(v float64, decimals int) string {
	if v <= 0 {
		return "--"
	}
	return l.Figure(v, decimals)
}

func (l Look) source(s quote.Source) string {
	switch s {
	case quote.Sina:
		return l.pick(string(s), "primary")
	case quote.Tencent:
		return l.pick(string(s), "fallback")
	}
	return ""
}

// Status is where q is from and when: "新浪 · 12-25 11:30".
func (l Look) Status(q quote.Quote) string {
	switch {
	case q.Bad:
		return l.pick("代码无效：数据源没有它", "unknown target")
	case q.Empty:
		return l.NotAnswered()
	case q.Source == "":
		return l.pick("尚无数据", "no data")
	}
	v := l.source(q.Source) + " · " + q.Stamp()
	switch {
	case q.Estimated:
		v += l.pick(" 估值", " est.")
	case q.Nav > 0:
		v += l.pick(" 净值", " committed")
	}
	return v
}

// Row is one quote as a list and the detail show it.
type Row struct {
	Name, Sub, Price, Change, Delta, Status string
	Tone                                    Tone // of Change and Delta
	Line                                    Tone // of the sparkline and chart
}

func (l Look) tone(v float64) Tone {
	switch {
	case l.Veiled || v == 0:
		return Plain
	case v > 0:
		return Up
	}
	return Down
}

func (l Look) Row(q quote.Quote, alias string) Row {
	r := Row{Name: l.Title(q, alias), Sub: q.Code, Price: "--", Change: "--", Status: l.Status(q), Line: Accent}
	if l.Veiled {
		r.Sub = l.source(q.Source)
		if r.Sub == "" {
			r.Sub = l.Status(q)
		}
	}
	if !l.Veiled && quote.IsCoin(q.Code) {
		r.Sub = l.Ticker(q.Code)
	}
	if q.Price <= 0 {
		return r
	}
	r.Price = l.Value(q.Price, q.Decimals)
	r.Change = signed(q.Percent, 2) + "%"
	r.Tone = l.tone(q.Percent)
	r.Delta = r.Change
	// A fund's percentage is not against the close its price is.
	// A change of price has no unit to hide behind.
	if q.PrevClose > 0 && !l.Veiled {
		r.Delta = signed(q.Price-q.PrevClose, q.Decimals) + "  " + r.Change
		if q.Percent != 0 {
			r.Delta = map[bool]string{true: "▲ ", false: "▼ "}[q.Percent > 0] + r.Delta
		}
	}
	if !l.Veiled {
		r.Line = l.tone(q.Percent)
	}
	return r
}

const figure = "\u2007" // as wide as a digit

func pad(v string, n int) string {
	return strings.Repeat(figure, max(0, n-len([]rune(v)))) + v
}

// Tray is the menu bar title for q. Its width stays put as values change.
func (l Look) Tray(q quote.Quote) string {
	if l.Veiled {
		if q.Price <= 0 {
			return "– " + pad("", 5) + " K/s"
		}
		arrow := "↑"
		if q.Percent < 0 {
			arrow = "↓"
		}
		return arrow + " " + pad(number(math.Abs(q.Percent), 2), 5) + " K/s"
	}
	if q.Price <= 0 {
		return pad("--", 10) + " " + pad("--", 7)
	}
	arrow := figure
	if q.Percent > 0 {
		arrow = "▲"
	} else if q.Percent < 0 {
		arrow = "▼"
	}
	return arrow + " " + pad(number(q.Price, q.Decimals), 8) + " " + pad(signed(q.Percent, 2)+"%", 7)
}

// Clock is the time of a point of a series, given as "0930".
func Clock(hhmm string) string {
	if len(hhmm) != 4 {
		return hhmm
	}
	return hhmm[:2] + ":" + hhmm[2:]
}

// Baseline labels the close before a series.
func (l Look) Baseline(v float64, decimals int) string {
	return l.pick("昨收 ", "baseline ") + l.Value(v, decimals)
}

func (l Look) Count(n int) string {
	return strconv.Itoa(n) + l.pick(" 项", " services")
}

// Picked counts what the panels show while it is being chosen.
func (l Look) Picked(n, of int) string {
	a, b := strconv.Itoa(n), strconv.Itoa(of)
	return l.pick("已选 "+a+" / "+b, a+" of "+b+" shown")
}

func (l Look) AskRemove(name string) string {
	return l.pick("删除“"+name+"”？", "Remove "+name+"?")
}

func (l Look) AddTo(group string) string {
	return l.pick("加入 "+group, "Add to "+group)
}

// Found is a search result as listed: veiled, no name and no real code.
func (l Look) Found(m quote.Match) string {
	if l.Veiled {
		return found(m.Code, m.Abbr)
	}
	if quote.IsCoin(m.Code) {
		return m.Name + "  " + l.Ticker(m.Code)
	}
	return m.Name + "  " + m.Code
}

func (l Look) Add() string { return l.pick("添加", "Add") }

// Ticker is what a coin is known by: BTC.
func (l Look) Ticker(code string) string { return strings.ToUpper(strings.TrimPrefix(code, "cc_")) }

// Chip offers a coin, by its name too where that says more than the ticker.
func (l Look) Chip(m quote.Match) string {
	switch m.Code {
	case "cc_btc", "cc_eth", "cc_xrp", "cc_doge":
		return m.Name + " " + l.Ticker(m.Code)
	}
	return l.Ticker(m.Code)
}

// OnExchange and OffExchange tell the two ways one fund is bought apart.
// Veiled the two already read as a service and a job.
func (l Look) OnExchange() string  { return l.pick("场内", "") }
func (l Look) OffExchange() string { return l.pick("场外", "") }

// NotAnswered is a code the source gave nothing for.
func (l Look) NotAnswered() string { return l.pick("数据源没有返回", "no data from source") }

// BackupUnreadable says which file is in the way when the copy is no use.
func (l Look) BackupUnreadable(path string) string {
	return l.pick("备份也读不了，请自己移走或修复后重开：", "the copy cannot be read either; move or repair, then reopen: ") + path
}

// BackupAt says where the copy to go back to is.
func (l Look) BackupAt(path string) string {
	return l.pick("上一份数据在 ", "previous copy: ") + path
}

// Restore is the button that goes back to it.
func (l Look) Restore() string { return l.pick("从备份恢复", "Use previous copy") }

// Searching is shown while a fund's name is looked up.
func (l Look) Searching() string { return l.pick("查询中…", "Looking up…") }

// DefaultGroup is the name of a fund group made because there was none.
// It is stored, and Group veils it like any other.
func DefaultGroup() string { return "默认" }

// Error says what went wrong. Errors the app does not know may quote an
// address or a code, so veiled they are not repeated.
func (l Look) Error(err error) string {
	if err == nil {
		return ""
	}
	for _, known := range []struct {
		err    error
		veiled string
	}{
		{store.ErrUnreadable, "cannot read the config file"},
		{store.ErrDamaged, "config file damaged, left untouched"},
		{store.ErrNewer, "config file is from a newer version, left untouched"},
		{store.ErrMissing, "config file is missing, a previous copy is there"},
		{store.ErrDuplicate, "already listed"},
		{store.ErrNoGroup, "no such group"},
		{store.ErrGroupName, "a group needs a name"},
		{store.ErrSameName, "that name is taken"},
		{store.ErrNotEmpty, "only an empty group can be deleted"},
		{store.ErrAlias, "use 1 to 16 lowercase letters, digits, . _ -"},
		{store.ErrHolding, "both need a number above 0"},
		{store.ErrRule, "needs a number; a latency above 0"},
		{vscode.ErrRead, "cannot read that file"},
		{vscode.ErrSyntax, "not a config file"},
		{vscode.ErrNothing, "nothing to restore in that file"},
		{quote.ErrFundCode, "a job id is 6 digits"},
		{quote.ErrNoName, "not found, or the source is down"},
	} {
		if errors.Is(err, known.err) {
			return l.pick(err.Error(), known.veiled)
		}
	}
	return l.pick(err.Error(), "request failed")
}

// NotExported is a failure to write the logs out.
func (l Look) NotExported(err error) string {
	return l.pick("导出失败："+err.Error(), "could not write that file")
}

// NotSaved is a failure to write the data file.
func (l Look) NotSaved(err error) string {
	return l.pick("保存失败："+err.Error(), "could not write the config file")
}

// ProtectNote says what staying out of captures does not promise.
func (l Look) ProtectNote(hideKey string) string {
	return l.pick("不保证有效，共享屏幕前请按 "+hideKey, "Not guaranteed. Press "+hideKey+" before sharing")
}

// LoginFailed is why opening at login is not as asked: the system may want
// the user to allow it.
func (l Look) LoginFailed(err error) string {
	return l.pick("开机启动没有设置成功："+err.Error(), "Allow it in the system's login items, then try again")
}

// Taken is a global shortcut that could not be registered.
func (l Look) Taken(key string) string {
	return l.pick("快捷键 "+key+" 注册失败，可能被占用，请在设置里改一个", "shortcut "+key+" is unavailable, choose another in Settings")
}
